package main

import (
	"testing"
	"time"
)

func TestToolbarHitRequiresButtonAndBothCoordinates(t *testing.T) {
	for _, tc := range []struct {
		recording bool
		x, y      int
		want      toolbarAction
	}{
		{false, 20, 20, toolStart}, {false, 180, 20, toolCancel},
		{false, 155, 20, toolNone}, {false, 20, 0, toolNone},
		{true, 120, 20, toolMouse}, {true, 160, 20, toolAnnotate},
		{true, 200, 20, toolFrame}, {true, 260, 20, toolPause},
		{true, 350, 20, toolDiscard}, {true, 430, 20, toolStop},
		{true, 20, 20, toolNone}, {true, 240, 20, toolNone},
		{true, 260, 55, toolNone}, {true, 410, 20, toolNone},
	} {
		if got := toolbarHit(tc.recording, tc.x, tc.y); got != tc.want {
			t.Errorf("hit(%v, %d, %d)=%v, want %v", tc.recording, tc.x, tc.y, got, tc.want)
		}
	}
}

func TestFrameDragThresholdReverseClampAndCancellation(t *testing.T) {
	r := PointRect{-100, -50, 200, 150}
	for _, sample := range []struct {
		w, h  int
		valid bool
	}{{0, 0, false}, {11, 30, false}, {30, 11, false}, {12, 12, true}, {30, 20, true}} {
		s := recordingToolState{placing: true, annotation: annotationFrame}
		if consumed, _ := s.input(inputLeftDown, r, 0, 0); !consumed {
			t.Fatal("annotation down leaked")
		}
		if consumed, _ := s.input(inputMove, r, sample.w, sample.h); consumed {
			t.Fatal("native cursor movement blocked")
		}
		if consumed, changed := s.input(inputLeftUp, r, sample.w, sample.h); !consumed || !changed {
			t.Fatal("drag release not handled")
		}
		if (s.sticker != nil) != sample.valid || s.dragging || s.placing || s.swallowLeft {
			t.Fatalf("size=%dx%d state=%+v", sample.w, sample.h, s)
		}
	}
	s := recordingToolState{placing: true, annotation: annotationFrame}
	s.input(inputLeftDown, r, 50, 50)
	s.input(inputMove, r, -500, -500)
	s.input(inputLeftUp, r, -500, -500)
	if s.sticker == nil || *s.sticker != (PointRect{-100, -50, 150, 100}) {
		t.Fatalf("reverse/clamped drag=%+v", s.sticker)
	}
	for _, cancel := range []toolInput{inputEscape, inputRightDown} {
		s = recordingToolState{placing: true, annotation: annotationFrame}
		s.input(inputLeftDown, r, 0, 0)
		s.input(inputMove, r, 50, 50)
		if consumed, changed := s.input(cancel, r, 50, 50); !consumed || !changed {
			t.Fatal("cancel not consumed")
		}
		if s.dragging || s.placing || s.sticker != nil {
			t.Fatal("cancel left annotation")
		}
		if consumed, _ := s.input(inputLeftUp, r, 60, 60); !consumed {
			t.Fatal("canceled drag leaked its left-up")
		}
		if cancel == inputRightDown {
			if consumed, _ := s.input(inputRightUp, r, 60, 60); !consumed {
				t.Fatal("cancel right-up leaked")
			}
		}
	}
}

func TestAnnotationLifecycleDoesNotReviveExpiredSticker(t *testing.T) {
	for _, age := range []time.Duration{0, 60 * time.Millisecond, 120 * time.Millisecond, time.Second, annotationHold, annotationHold + 125*time.Millisecond} {
		scale, alpha, alive := recordingAnnotationVisual(age)
		if !alive || scale < .89 || scale > 1.02 || alpha == 0 {
			t.Fatalf("age=%v scale=%v alpha=%d alive=%v", age, scale, alpha, alive)
		}
	}
	_, half, _ := recordingAnnotationVisual(annotationHold + 125*time.Millisecond)
	if half < 126 || half > 128 {
		t.Fatal("fade midpoint is not smooth")
	}
	for _, age := range []time.Duration{-1, annotationHold + annotationFade, 3 * time.Second} {
		if _, alpha, alive := recordingAnnotationVisual(age); alive || alpha != 0 {
			t.Fatal("annotation outlived deadline")
		}
	}
	s := recordingToolState{placing: true}
	r := PointRect{0, 0, 200, 200}
	s.input(inputLeftDown, r, 50, 50)
	s.input(inputLeftUp, r, 110, 90)
	first := s.revision
	s.placing = true
	s.input(inputLeftDown, r, 50, 50)
	s.input(inputLeftUp, r, 110, 90)
	if s.revision != first+1 {
		t.Fatal("same-position replacement did not restart lifecycle")
	}
}

func TestDraggedArrowAllDirectionsAndSourceEndpoints(t *testing.T) {
	r := PointRect{-1200, -200, 800, 600}
	for _, offset := range [][2]int{{100, 0}, {-100, 0}, {0, 100}, {0, -100}, {70, 70}, {-70, 70}, {70, -70}, {-70, -70}} {
		s := recordingToolState{placing: true, annotation: annotationArrow}
		s.input(inputLeftDown, r, -800, 100)
		if s.sticker != nil || !s.dragging {
			t.Fatal("single down placed a fixed arrow")
		}
		x, y := -800+offset[0], 100+offset[1]
		if consumed, _ := s.input(inputMove, r, x, y); consumed {
			t.Fatal("cursor froze during drawing")
		}
		s.input(inputLeftUp, r, x, y)
		if s.sticker == nil || s.stickerKind != annotationArrow || s.stickerArrow != (recordingArrow{-800, 100, x, y}) || s.placing {
			t.Fatalf("drag endpoints lost: %+v", s)
		}
		before := s.stickerArrow
		s.dragScaleX, s.dragScaleY = 1.5, 1.5 // switching F2 must not rewrite saved endpoints.
		if s.stickerArrow != before {
			t.Fatal("F2 moved committed arrow")
		}
	}
}

func TestPlacementCancellationConsumesMatchedClickOnly(t *testing.T) {
	r := PointRect{100, 100, 400, 300}
	for _, tc := range []struct {
		kind        toolInput
		x, y        int
		wantSticker bool
	}{
		{inputLeftDown, 200, 200, false},
		{inputLeftDown, 99, 200, false},
		{inputRightDown, 200, 200, false},
		{inputEscape, 0, 0, false},
	} {
		s := recordingToolState{placing: true}
		consumed, changed := s.input(tc.kind, r, tc.x, tc.y)
		if s.dragging {
			s.input(inputEscape, r, tc.x, tc.y)
		}
		if !consumed || !changed || s.placing || (s.sticker != nil) != tc.wantSticker {
			t.Fatalf("invalid placement exit: %+v", s)
		}
		if tc.kind != inputEscape {
			up := inputLeftUp
			if tc.kind == inputRightDown {
				up = inputRightUp
			}
			if consumed, changed := s.input(up, r, tc.x, tc.y); !consumed || changed {
				t.Fatal("matching mouse up leaked")
			}
		}
		if consumed, _ := s.input(inputLeftDown, r, 200, 200); consumed {
			t.Fatal("normal click swallowed after placement ended")
		}
	}
}

func TestArrowShortDragAndF2ThresholdCancellation(t *testing.T) {
	r := PointRect{-100, -100, 400, 400}
	for _, sample := range []struct {
		x, y   int
		sx, sy float64
		valid  bool
	}{{0, 0, 1, 1, false}, {15, 0, 1, 1, false}, {16, 0, 1, 1, true}, {11, 11, 1, 1, false}, {12, 12, 1, 1, true}, {11, 0, 1.5, 1.5, true}} {
		s := recordingToolState{placing: true, annotation: annotationArrow, dragScaleX: sample.sx, dragScaleY: sample.sy}
		s.input(inputLeftDown, r, 0, 0)
		s.input(inputMove, r, sample.x, sample.y)
		s.input(inputLeftUp, r, sample.x, sample.y)
		if (s.sticker != nil) != sample.valid {
			t.Fatalf("short drag validation %+v -> %+v", sample, s)
		}
	}
	for _, cancel := range []toolInput{inputEscape, inputRightDown} {
		s := recordingToolState{placing: true, annotation: annotationArrow}
		s.input(inputLeftDown, r, 0, 0)
		s.input(inputMove, r, 50, 40)
		s.input(cancel, r, 50, 40)
		if consumed, _ := s.input(inputLeftUp, r, 80, 70); !consumed || s.sticker != nil || s.dragging || s.placing {
			t.Fatal("canceled arrow leaked or committed")
		}
		if cancel == inputRightDown {
			if consumed, _ := s.input(inputRightUp, r, 80, 70); !consumed {
				t.Fatal("right cancellation leaked up")
			}
		}
	}
}
