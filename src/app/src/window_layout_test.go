//go:build windows

package main

import (
	"runtime"
	"syscall"
	"testing"
	"unsafe"
)

func TestToolbarPositionStaysVisible(t *testing.T) {
	vsx, vsy, vsw, vsh = 0, 0, 1920, 1080
	for _, rect := range []PointRect{{20, 20, 400, 300}, {1500, 700, 400, 300}, {100, 820, 400, 240}} {
		selected = rect
		x, y, w, h, ok := barRect(false)
		if !ok || x < vsx || y < vsy || x+w > vsx+vsw || y+h > vsy+vsh {
			t.Fatalf("toolbar off screen for %+v: %d,%d %dx%d", rect, x, y, w, h)
		}
	}
}

func TestRecordingToolbarVisibleForFullScreenAndNegativeOrigin(t *testing.T) {
	for _, screen := range []PointRect{{0, 0, 1920, 1080}, {-1920, -1080, 1920, 1080}} {
		vsx, vsy, vsw, vsh = screen.X, screen.Y, screen.W, screen.H
		selected = screen
		for _, recording := range []bool{false, true} {
			x, y, w, h, ok := barRect(recording)
			if !ok || x < vsx || y < vsy || x+w > vsx+vsw || y+h > vsy+vsh {
				t.Fatalf("toolbar not reachable: screen=%+v recording=%v bar=%d,%d %dx%d", screen, recording, x, y, w, h)
			}
		}
	}
}

func TestSelectionCancelWithoutFocus(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app = &App{}
	registerWndClass("ClipRecCancelTest", syscall.NewCallback(wndProc))
	hostWnd = createWnd("ClipRecCancelTest", 0, WS_POPUP, -3000, -3000, 10, 10, 0)
	if hostWnd == 0 {
		t.Fatal("cannot create host")
	}
	defer func() {
		if overWnd != 0 {
			call(pDestroyWindow, overWnd)
			overWnd = 0
		}
		call(pDestroyWindow, hostWnd)
		hostWnd = 0
	}()
	overWnd = createWnd("ClipRecCancelTest", WS_EX_LAYERED, WS_POPUP|WS_VISIBLE, -3000, -3000, 50, 50, 0)
	if overWnd == 0 {
		t.Fatal("cannot create selection overlay")
	}
	h := overWnd
	app.recording = true
	wndProc(hostWnd, WM_CANCEL_SELECTION, 0, 0)
	if overWnd != h {
		t.Fatal("escape must not cancel during recording")
	}
	app.recording = false
	key := uint32(0x1b)
	keyboardHook(0, WM_KEYDOWN, uintptr(unsafe.Pointer(&key)))
	var msg winMSG
	if call(user32.NewProc("PeekMessageW"), uintptr(unsafe.Pointer(&msg)), hostWnd, WM_CANCEL_SELECTION, WM_CANCEL_SELECTION, 1) == 0 {
		t.Fatal("escape was not posted")
	}
	call(pDispatchMessage, uintptr(unsafe.Pointer(&msg)))
	if overWnd != 0 || call(user32.NewProc("IsWindow"), h) != 0 {
		t.Fatal("overlay was not destroyed")
	}
}

func TestLauncherAndSelectionDismissal(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app = &App{}
	vsx, vsy, vsw, vsh = -3000, -3000, 1920, 1080
	registerWndClass("ClipRecOverlayV02", syscall.NewCallback(wndProc))
	defer clearOverlay()
	assertLauncher := func() {
		t.Helper()
		if overWnd != 0 || !launcherVisible || barWnd == 0 {
			t.Fatalf("expected launcher without mask: overlay=%d launcher=%v bar=%d", overWnd, launcherVisible, barWnd)
		}
	}
	showLauncher()
	assertLauncher()
	beginSelection()
	h := overWnd
	if h == 0 || launcherVisible {
		t.Fatal("selection was not opened")
	}
	// A click or an undersized drag must not leave the desktop masked.
	wndProc(h, WM_LBUTTONDOWN, 0, 0)
	wndProc(h, WM_LBUTTONUP, 0, uintptr(20|(20<<16)))
	assertLauncher()
	if call(user32.NewProc("IsWindow"), h) != 0 {
		t.Fatal("undersized selection left its mask alive")
	}
	beginSelection()
	wndProc(overWnd, WM_RBUTTONUP, 0, 0)
	assertLauncher()
	beginSelection()
	h = overWnd
	wndProc(h, WM_LBUTTONDOWN, 0, 0)
	wndProc(h, WM_LBUTTONUP, 0, uintptr(400|(300<<16)))
	if overWnd != 0 || launcherVisible || barWnd == 0 || selected.W != 400 || selected.H != 300 {
		t.Fatal("valid selection did not dismiss mask and show recording controls")
	}
	if call(user32.NewProc("IsWindow"), h) != 0 {
		t.Fatal("valid selection left its mask alive")
	}
}
