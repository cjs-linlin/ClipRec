//go:build windows

package main

import (
	"crypto/sha256"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"
)

func TestAnnotationThresholdTracksCurrentPresentedF2View(t *testing.T) {
	oldState, oldRegion, oldView := toolbarState, selected, presentedRecordingView.Load()
	defer func() { toolbarState, selected = oldState, oldRegion; presentedRecordingView.Store(oldView) }()
	selected = PointRect{-100, -100, 400, 400}
	for _, zoomAtRelease := range []bool{true, false} {
		toolbarState = recordingToolState{placing: true, annotation: annotationArrow}
		presentedRecordingView.Store(nil)
		if !zoomAtRelease {
			presentedRecordingView.Store(&recordingViewTransform{selected, ZoomViewport{Width: 600, Height: 600, SX: 1.5, SY: 1.5}})
		}
		syncRecordingAnnotationScale()
		toolbarState.input(inputLeftDown, selected, 0, 0)
		toolbarState.input(inputMove, selected, 11, 0)
		if zoomAtRelease {
			presentedRecordingView.Store(&recordingViewTransform{selected, ZoomViewport{Width: 600, Height: 600, SX: 1.5, SY: 1.5}})
		} else {
			presentedRecordingView.Store(nil)
		}
		syncRecordingAnnotationScale()
		toolbarState.input(inputLeftUp, selected, 11, 0)
		if (toolbarState.sticker != nil) != zoomAtRelease {
			t.Fatal("16px threshold used the start scale instead of current visible scale")
		}
		if zoomAtRelease && toolbarState.stickerArrow != (recordingArrow{0, 0, 11, 0}) {
			t.Fatal("F2 threshold rewrote source endpoints")
		}
	}
}

func TestCleanupRetainsConsumedInputUntilRelease(t *testing.T) {
	previousTools, previousState, previousCursor := recordTools, toolbarState, recordCursor
	defer func() { recordTools, toolbarState, recordCursor = previousTools, previousState, previousCursor }()
	recordTools = recordingToolRuntime{active: true, escapeConsumed: true}
	recordCursor = cursorReplacement{} // No actual cursor replacement in this test.
	toolbarState = recordingToolState{placing: true, swallowLeft: true, swallowRight: true, sticker: &PointRect{1, 2, 3, 4}}
	cleanupRecordingTools()
	if recordTools.active || toolbarState.placing || toolbarState.sticker != nil {
		t.Fatal("recording effects survived cleanup")
	}
	for _, kind := range []toolInput{inputLeftUp, inputRightUp} {
		if consumed, _ := toolbarState.input(kind, PointRect{}, 0, 0); !consumed {
			t.Fatal("consumed mouse-down lost its matching up during cleanup")
		}
	}
	if !recordingToolKey(0x1b, false, true) || recordTools.escapeConsumed {
		t.Fatal("consumed Escape lost matching key-up")
	}
}

// Render the real GDI toolbar into memory, without creating/activating a
// desktop window, installing hooks, replacing cursors or simulating input.
func TestToolbarNativeOffscreenRendering(t *testing.T) {
	if unsafe.Sizeof(bitmapInfoHeader{}) != 40 || unsafe.Sizeof(winPoint{}) != 8 {
		t.Fatal("invalid Win32 bitmap ABI")
	}
	previous, previousStarted := toolbarState, startedAt
	defer func() { toolbarState, startedAt = previous, previousStarted }()
	previousSession, previousStopping, previousMotion := captureSession, captureStopping, toolbarMotion
	defer func() {
		captureSession, captureStopping, toolbarMotion = previousSession, previousStopping, previousMotion
	}()
	var firstWaitFrame [32]byte
	startedAt = time.Now().Add(-12 * time.Second)
	for _, state := range []struct {
		name               string
		recording, placing bool
		kind               annotationKind
		waiting            bool
		phase              recordingSessionPhase
		age                time.Duration
		reduced            bool
	}{
		{name: "ready"},
		{name: "recording", recording: true},
		{name: "annotation", recording: true, placing: true, kind: annotationArrow},
		{name: "wait-0", recording: true, waiting: true, phase: recordingSessionStopping},
		{name: "wait-90", recording: true, waiting: true, phase: recordingSessionStopping, age: 275 * time.Millisecond},
		{name: "wait-reduced", recording: true, waiting: true, phase: recordingSessionStopping, age: 275 * time.Millisecond, reduced: true},
		{name: "wait-open", recording: true, waiting: true, phase: recordingSessionComplete},
		{name: "wait-cancel", recording: true, waiting: true, phase: recordingSessionCanceling},
	} {
		t.Run(state.name, func(t *testing.T) {
			toolbarState = recordingToolState{annotation: state.kind, placing: state.placing}
			captureStopping, toolbarMotion = state.waiting, !state.reduced
			captureSession = &recordingSession{phase: state.phase, ops: recordingSessionOps{now: time.Now}}
			width, _ := toolbarLayout(state.recording)
			dc := call(gdi32.NewProc("CreateCompatibleDC"), 0)
			if dc == 0 {
				t.Fatal("CreateCompatibleDC failed")
			}
			defer call(gdi32.NewProc("DeleteDC"), dc)
			header := bitmapInfoHeader{Size: 40, Width: int32(width), Height: -toolbarHeight, Planes: 1, BitCount: 32}
			var bits uintptr
			bitmap := call(gdi32.NewProc("CreateDIBSection"), dc, uintptr(unsafe.Pointer(&header)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
			if bitmap == 0 || bits == 0 {
				t.Fatal("CreateDIBSection failed")
			}
			defer call(pDeleteObject, bitmap)
			old := call(pSelectObject, dc, bitmap)
			defer call(pSelectObject, dc, old)
			draw := func(buffer uintptr) { paintRecordingToolbarAt(buffer, state.recording, time.Unix(0, int64(state.age))) }
			paintToolbarBuffered(dc, width, toolbarHeight, draw)
			resourceCount := func() uintptr {
				return call(user32.NewProc("GetGuiResources"), call(kernel32.NewProc("GetCurrentProcess")), 0)
			}
			before := resourceCount()
			for frame := 0; frame < 16; frame++ {
				paintToolbarBuffered(dc, width, toolbarHeight, draw)
			}
			if after := resourceCount(); before != 0 && after > before+1 {
				t.Fatalf("Buffered toolbar leaked GDI objects: %d -> %d", before, after)
			}
			call(gdi32.NewProc("GdiFlush"))
			pixels := unsafe.Slice((*byte)(unsafe.Pointer(bits)), width*toolbarHeight*4)
			output := image.NewNRGBA(image.Rect(0, 0, width, toolbarHeight))
			for y := 0; y < toolbarHeight; y++ {
				for x := 0; x < width; x++ {
					i := (y*width + x) * 4
					output.SetNRGBA(x, y, color.NRGBA{pixels[i+2], pixels[i+1], pixels[i], 255})
				}
			}
			if got := output.NRGBAAt(2, 2); got != (color.NRGBA{36, 40, 47, 255}) {
				t.Fatalf("background=%v", got)
			}
			buttonX := 12
			if state.recording {
				buttonX = 424
			}
			if got := output.NRGBAAt(buttonX, 20); !state.waiting && got != (color.NRGBA{197, 61, 76, 255}) {
				t.Fatalf("primary button=%v", got)
			}
			if state.waiting {
				want := color.NRGBA{36, 40, 47, 255}
				if editorWaitPresentation(state.phase).canCancel {
					want = color.NRGBA{48, 53, 62, 255}
				}
				if got := output.NRGBAAt(editorWaitCancelRect().X+7, 20); got != want {
					t.Fatalf("Cancel availability rendering=%v want=%v", got, want)
				}
				hash := sha256.Sum256(output.Pix)
				if state.name == "wait-0" {
					firstWaitFrame = hash
				}
				if state.name == "wait-90" && hash == firstWaitFrame {
					t.Fatal("Spinner did not advance between frames")
				}
				if state.reduced && hash != firstWaitFrame {
					t.Fatal("Reduced-motion indicator still moved")
				}
			}
			if dir := os.Getenv("CLIPREC_G1_RENDER_DIR"); dir != "" {
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				file, err := os.Create(filepath.Join(dir, "toolbar-"+state.name+".png"))
				if err != nil {
					t.Fatal(err)
				}
				err = png.Encode(file, output)
				closeErr := file.Close()
				if err != nil {
					t.Fatal(err)
				}
				if closeErr != nil {
					t.Fatal(closeErr)
				}
			}
		})
	}
}
