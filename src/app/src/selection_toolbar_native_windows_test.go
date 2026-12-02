//go:build windows

package main

import (
	"bytes"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// Real Win32 calls, on an owned hidden HWND. Never shows/activates a window,
// hooks input, changes a cursor, or captures desktop pixels.
func TestToolbarNativeHiddenLayeredPixelReplacement(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	callback := syscall.NewCallback(func(hwnd uintptr, message uint32, wparam, lparam uintptr) uintptr {
		return call(pDefWindowProc, hwnd, uintptr(message), wparam, lparam)
	})
	registerWndClass("ClipRecHiddenToolbarRegression", callback)
	defer func() {
		call(user32.NewProc("UnregisterClassW"), uintptr(unsafe.Pointer(utf("ClipRecHiddenToolbarRegression"))), call(pGetModuleHandle, 0))
	}()
	w := createWnd("ClipRecHiddenToolbarRegression", selectionToolbarStyles, WS_POPUP, -32000, -32000, 240, 56, 0)
	if w == 0 {
		t.Fatal("hidden window creation failed")
	}
	defer call(pDestroyWindow, w)
	var surface rpDIB
	defer surface.close()
	if err := surface.create(240, 56); err != nil {
		t.Fatal(err)
	}
	pixels := surface.pixels()
	for i := 0; i < len(pixels); i += 4 {
		pixels[i+2] = 255
		pixels[i+3] = 255
	}
	position, size, origin := winPoint{-32000, -32000}, winPoint{240, 56}, winPoint{}
	blend := [4]byte{0, 0, 255, 1}
	update := user32.NewProc("UpdateLayeredWindow")
	r, _, err := update.Call(w, 0, uintptr(unsafe.Pointer(&position)), uintptr(unsafe.Pointer(&size)), surface.dc, uintptr(unsafe.Pointer(&origin)), 0, uintptr(unsafe.Pointer(&blend)), 2)
	if r == 0 {
		t.Fatalf("initial hidden publication: %v", err)
	}
	for i := 0; i < len(pixels); i += 4 {
		pixels[i+2] = 0
		pixels[i+1] = 255
	}
	r, _, err = update.Call(w, 0, 0, 0, surface.dc, uintptr(unsafe.Pointer(&origin)), 0, uintptr(unsafe.Pointer(&blend)), 2)
	if r == 0 {
		t.Fatalf("stationary hidden replacement: %v", err)
	}
	if call(user32.NewProc("IsWindowVisible"), w) != 0 {
		t.Fatal("test window unexpectedly visible")
	}
	t.Log("initial and stationary replacements accepted by Win32; window remained hidden")
}

func TestToolbarNativeProductionStatePixels(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	callback := syscall.NewCallback(func(hwnd uintptr, message uint32, wparam, lparam uintptr) uintptr {
		return wndProc(hwnd, message, wparam, lparam)
	})
	registerWndClass("ClipRecHiddenToolbarState", callback)
	defer func() {
		call(user32.NewProc("UnregisterClassW"), uintptr(unsafe.Pointer(utf("ClipRecHiddenToolbarState"))), call(pGetModuleHandle, 0))
	}()
	w := createWnd("ClipRecHiddenToolbarState", selectionToolbarStyles, WS_POPUP, -32000, -32000, 526, 56, 0)
	if w == 0 {
		t.Fatal("hidden window creation failed")
	}
	defer call(pDestroyWindow, w)
	oldApp, oldBar, oldSession := app, barWnd, captureSession
	oldStart, oldStop, oldRequest := captureStarting, captureStopping, captureStopRequested
	oldTools, oldState, oldSnapshot := recordTools, toolbarState, recordingAnnotationState.Load()
	oldSurface, oldVisible, oldCache, oldLayout := selectionToolbarSurface, selectionToolbarVisible, selectionToolbarCache, selectionToolbarLayout
	oldSelected, oldLauncher := selected, launcherVisible
	oldX, oldY, oldW, oldH := vsx, vsy, vsw, vsh
	defer func() {
		selectionToolbarSurface.close()
		app, barWnd, captureSession = oldApp, oldBar, oldSession
		captureStarting, captureStopping, captureStopRequested = oldStart, oldStop, oldRequest
		recordTools, toolbarState = oldTools, oldState
		recordingAnnotationState.Store(oldSnapshot)
		selectionToolbarSurface, selectionToolbarVisible, selectionToolbarCache, selectionToolbarLayout = oldSurface, oldVisible, oldCache, oldLayout
		selected, launcherVisible = oldSelected, oldLauncher
		vsx, vsy, vsw, vsh = oldX, oldY, oldW, oldH
	}()
	app, barWnd = &App{recording: true}, w
	now := time.Now()
	captureSession = newRecordingSession("unused", recordingSessionOps{now: func() time.Time { return now }})
	defer captureSession.cancelJoin()
	captureStarting, captureStopping = true, false
	recordTools, toolbarState = recordingToolRuntime{active: true}, recordingToolState{}
	selectionToolbarSurface, selectionToolbarCache = rpDIB{}, selectionToolbarPaintCache{}
	selectionToolbarVisible = true // Suppress ShowWindow; the owned HWND stays hidden.
	selectionToolbarLayout.valid = false
	selected, launcherVisible = PointRect{-32000, -32000, 800, 600}, false
	vsx, vsy, vsw, vsh = -32000, -32000, 1000, 800
	if err := presentToolbar(true); err != nil {
		t.Fatal(err)
	}
	before := append([]byte(nil), selectionToolbarSurface.pixels()...)
	captureSession.phase, captureSession.activeAt = recordingSessionRecording, now
	// A delayed/lost worker notification must not strand a live session at
	// Starting. Exercise the real bar timer, not a fake presenter or handler.
	wndProc(w, WM_TIMER, 1, 0)
	if captureStarting || selectionToolbarCache.visual.starting {
		t.Fatal("native recording transition kept starting state")
	}
	if bytes.Equal(before, selectionToolbarSurface.pixels()) {
		t.Fatal("recording transition left starting pixels unchanged")
	}
	for _, action := range []toolbarAction{toolAnnotate, toolFrame, toolMouse} {
		before = append(before[:0], selectionToolbarSurface.pixels()...)
		recordingToolbarAction(action)
		if bytes.Equal(before, selectionToolbarSurface.pixels()) {
			t.Fatalf("native tool %v left pixels unchanged", action)
		}
	}
	before = append(before[:0], selectionToolbarSurface.pixels()...)
	now = now.Add(2 * time.Second)
	wndProc(w, WM_TIMER, 1, 0)
	if selectionToolbarCache.second != 2 || bytes.Equal(before, selectionToolbarSurface.pixels()) {
		t.Fatal("native clock pixels unchanged")
	}
	// A click must also reconcile before its Starting/busy gate, without
	// waiting for either the next tick or a queued worker notification.
	captureStarting = true
	_, buttons := toolbarLayout(true)
	for _, button := range buttons {
		if button.action == toolAnnotate {
			x, y := button.rect.X+button.rect.W/2, button.rect.Y+button.rect.H/2
			wndProc(w, WM_LBUTTONUP, 0, uintptr(uint16(x))|uintptr(uint16(y))<<16)
		}
	}
	if captureStarting || !toolbarState.placing || toolbarState.annotation != annotationArrow {
		t.Fatal("tool click did not recover stale starting flag")
	}
	// Use a real queued native message and DispatchMessage, not a direct
	// invocation of the encoder-start handler.
	captureStarting = true
	if ok, _, err := pPostMessage.Call(w, WM_CAPTURE_STARTED, 0, 0); ok == 0 {
		t.Fatal(err)
	}
	var message winMSG
	if call(user32.NewProc("PeekMessageW"), uintptr(unsafe.Pointer(&message)), w, WM_CAPTURE_STARTED, WM_CAPTURE_STARTED, 1) == 0 {
		t.Fatal("state notification was not queued")
	}
	call(pDispatchMessage, uintptr(unsafe.Pointer(&message)))
	if captureStarting || selectionToolbarCache.visual.starting {
		t.Fatal("queued start notification did not converge")
	}
	if call(user32.NewProc("IsWindowVisible"), w) != 0 {
		t.Fatal("test window unexpectedly visible")
	}
	barWnd = 0 // Do not route destruction through production recording cleanup.
}
