//go:build windows

package main

import (
	"runtime"
	"testing"
	"unsafe"
)

func TestRecordingToolbarPublishesStartToolAndTimerChangesWithoutPaint(t *testing.T) {
	oldApp, oldBar, oldSession := app, barWnd, captureSession
	oldStart, oldStop, oldRequest := captureStarting, captureStopping, captureStopRequested
	oldPresenter, oldTools, oldState := recordingToolbarPresenter, recordTools, toolbarState
	oldSnapshot := recordingAnnotationState.Load()
	defer func() {
		app, barWnd, captureSession = oldApp, oldBar, oldSession
		captureStarting, captureStopping, captureStopRequested = oldStart, oldStop, oldRequest
		recordingToolbarPresenter, recordTools, toolbarState = oldPresenter, oldTools, oldState
		recordingAnnotationState.Store(oldSnapshot)
	}()
	app, barWnd = &App{recording: true}, 1 // Fake HWND: no native window is created.
	captureSession = newRecordingSession("unused", recordingSessionOps{})
	defer captureSession.cancelJoin()
	captureSession.phase = recordingSessionRecording
	captureStarting, captureStopping = true, false
	recordTools = recordingToolRuntime{active: true}
	toolbarState = recordingToolState{}
	calls := 0
	recordingToolbarPresenter = func(recording bool) error {
		calls++
		if !recording || captureStarting {
			t.Fatal("recording still presented as starting")
		}
		return nil
	}
	updateCaptureSessionUI()
	if calls != 1 || captureStarting {
		t.Fatal("encoder-start notification did not immediately replace starting pixels")
	}
	for i, action := range []toolbarAction{toolAnnotate, toolFrame, toolMouse} {
		recordingToolbarAction(action)
		if calls != i+2 {
			t.Fatal("tool switch waited for WM_PAINT")
		}
		if action == toolMouse && toolbarState.placing || action != toolMouse && !toolbarState.placing {
			t.Fatal("tool mode did not change")
		}
		if action == toolAnnotate && toolbarState.annotation != annotationArrow || action == toolFrame && toolbarState.annotation != annotationFrame {
			t.Fatal("wrong annotation selected")
		}
	}
	wndProc(barWnd, WM_TIMER, 1, 0)
	if calls != 5 {
		t.Fatal("clock timer did not publish the layered pixels directly")
	}
}

func TestSelectionToolbarPlacement(t *testing.T) {
	for _, tc := range []struct {
		name            string
		selection, work PointRect
		want            PointRect
	}{
		{"below", PointRect{300, 200, 600, 300}, PointRect{0, 0, 1920, 1040}, PointRect{480, 512, 240, 56}},
		{"above-bottom", PointRect{300, 700, 600, 330}, PointRect{0, 0, 1920, 1040}, PointRect{480, 632, 240, 56}},
		{"negative-left-monitor", PointRect{-1900, 100, 400, 300}, PointRect{-1920, 0, 1920, 1040}, PointRect{-1820, 412, 240, 56}},
		{"upper-monitor", PointRect{200, -1100, 600, 900}, PointRect{0, -1200, 1920, 1200}, PointRect{380, -188, 240, 56}},
		{"full-height", PointRect{0, 0, 1920, 1040}, PointRect{0, 0, 1920, 1040}, PointRect{840, 12, 240, 56}},
		{"right-edge", PointRect{1830, 100, 90, 300}, PointRect{0, 0, 1920, 1040}, PointRect{1680, 412, 240, 56}},
		{"monitor-gap-clamp", PointRect{-100, 100, 200, 300}, PointRect{0, 0, 1920, 1040}, PointRect{0, 412, 240, 56}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := placeSelectionToolbar(tc.selection, tc.work, 240, 56)
			if got != tc.want {
				t.Fatalf("placement=%+v want=%+v", got, tc.want)
			}
			if got.X < tc.work.X || got.Y < tc.work.Y || got.X+got.W > tc.work.X+tc.work.W || got.Y+got.H > tc.work.Y+tc.work.H {
				t.Fatal("toolbar left the chosen monitor work area")
			}
		})
	}
}

func TestSelectionToolbarOwnMemoryCompletePremultipliedSurface(t *testing.T) {
	// Own-memory DIBs only: no native window, desktop pixels or input changes.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var surface rpDIB
	defer surface.close()
	for _, tc := range []struct {
		recording, launcher bool
		width, height       int
	}{{false, false, 240, 56}, {false, true, 360, 54}, {true, false, 526, 56}, {false, false, 240, 56}} {
		if err := renderToolbarSurface(&surface, tc.recording, tc.launcher, tc.width, tc.height); err != nil {
			t.Fatal(err)
		}
		pixels := surface.pixels()
		if len(pixels) != tc.width*tc.height*4 || pixels[3] != 0 || pixels[(tc.height/2*tc.width+tc.width/2)*4+3] != 255 {
			t.Fatal("surface is incomplete or lacks rounded transparent corners")
		}
		for i := 0; i < len(pixels); i += 4 {
			if pixels[i] > pixels[i+3] || pixels[i+1] > pixels[i+3] || pixels[i+2] > pixels[i+3] {
				t.Fatal("non-premultiplied toolbar pixel")
			}
		}
	}
	if selectionToolbarStyles&WS_EX_NOACTIVATE == 0 || selectionToolbarStyles&WS_EX_LAYERED == 0 || unsafe.Sizeof(selectionToolbarMonitorInfo{}) != 40 {
		t.Fatal("nonactivating layer or monitor ABI invalid")
	}
}

func TestSelectionToolbarClockAndPositionRefreshPlan(t *testing.T) {
	bounds := PointRect{300, 700, 526, 56}
	visual := selectionToolbarVisual{recording: true}
	cache := selectionToolbarPaintCache{valid: true, bounds: bounds, visual: visual, second: 9}
	if full, clock, moved := toolbarRenderPlan(cache, bounds, visual, 9); full || clock || moved {
		t.Fatal("unchanged subsecond tick must publish nothing")
	}
	if full, clock, moved := toolbarRenderPlan(cache, bounds, visual, 10); full || !clock || moved {
		t.Fatal("whole-second tick must redraw only its fixed clock cell")
	}
	shifted := bounds
	shifted.X++
	if full, clock, moved := toolbarRenderPlan(cache, shifted, visual, 9); full || clock || !moved {
		t.Fatal("a legitimate selection move should retain its cached pixels")
	}
	visual.paused = true
	if full, _, moved := toolbarRenderPlan(cache, bounds, visual, 9); !full || moved {
		t.Fatal("state/button update must not move the toolbar")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var surface rpDIB
	defer surface.close()
	if err := renderToolbarSurface(&surface, true, false, 526, 56); err != nil {
		t.Fatal(err)
	}
	before := append([]byte(nil), surface.pixels()...)
	paintRecordingClock(surface.dc)
	rpG("GdiFlush")
	after := surface.pixels()
	for y := 0; y < 56; y++ {
		for x := 0; x < 526; x++ {
			if x >= int(recordingToolbarClockRect.Left) && x < int(recordingToolbarClockRect.Right) && y >= int(recordingToolbarClockRect.Top) && y < int(recordingToolbarClockRect.Bottom) {
				continue
			}
			i := (y*526 + x) * 4
			for c := 0; c < 4; c++ {
				if before[i+c] != after[i+c] {
					t.Fatal("clock update changed a button or toolbar edge")
				}
			}
		}
	}
}
