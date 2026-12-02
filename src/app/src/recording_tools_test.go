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
		{true, 200, 20, toolFrame}, {true, 260, 20, toolStop},
		{true, 20, 20, toolNone}, {true, 240, 20, toolNone},
		{true, 260, 55, toolNone}, {true, 346, 20, toolNone},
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
	s.place(r, 100, 100, 96, 96)
	first := s.revision
	s.placing = true
	s.place(r, 100, 100, 96, 96)
	if s.revision != first+1 {
		t.Fatal("same-position replacement did not restart lifecycle")
	}
}

func TestPlacementCancelAndReplacementPreservePointer(t *testing.T) {
	r := PointRect{-1200, -200, 800, 600}
	s := recordingToolState{placing: true}
	if !s.place(r, -1199, -199, 96, 96) || s.placing {
		t.Fatalf("one-shot placement lost previous mode: %+v", s)
	}
	first := *s.sticker
	if first.X < r.X || first.Y < r.Y {
		t.Fatal("sticker escaped region")
	}
	s.placing = true
	if !s.place(r, -401, 399, 96, 96) || *s.sticker == first {
		t.Fatal("did not replace sticker")
	}
	if s.sticker.X+s.sticker.W > r.X+r.W || s.sticker.Y+s.sticker.H > r.Y+r.H {
		t.Fatal("sticker escaped bottom/right edge")
	}
	retained := *s.sticker
	s.placing = true
	if s.place(r, -400, 399, 96, 96) || s.placing || *s.sticker != retained {
		t.Fatal("outside click must cancel without replacing sticker")
	}
	s.placing = true
	s.cancelPlacement()
	if s.placing || *s.sticker != retained {
		t.Fatal("cancel changed pointer or old sticker")
	}
}

func TestPlacementCancellationConsumesMatchedClickOnly(t *testing.T) {
	r := PointRect{100, 100, 400, 300}
	for _, tc := range []struct {
		kind        toolInput
		x, y        int
		wantSticker bool
	}{
		{inputLeftDown, 200, 200, true},
		{inputLeftDown, 99, 200, false},
		{inputRightDown, 200, 200, false},
		{inputEscape, 0, 0, false},
	} {
		s := recordingToolState{placing: true}
		consumed, changed := s.input(tc.kind, r, tc.x, tc.y)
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
