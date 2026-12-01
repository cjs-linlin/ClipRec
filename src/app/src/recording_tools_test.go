package main

import "testing"

func TestToolbarHitRequiresButtonAndBothCoordinates(t *testing.T) {
	for _, tc := range []struct {
		recording bool
		x, y      int
		want      toolbarAction
	}{
		{false, 20, 20, toolStart}, {false, 180, 20, toolCancel},
		{false, 155, 20, toolNone}, {false, 20, 0, toolNone},
		{true, 120, 20, toolMouse}, {true, 160, 20, toolHand},
		{true, 200, 20, toolAnnotate}, {true, 260, 20, toolStop},
		{true, 20, 20, toolNone}, {true, 240, 20, toolNone},
		{true, 260, 55, toolNone}, {true, 346, 20, toolNone},
	} {
		if got := toolbarHit(tc.recording, tc.x, tc.y); got != tc.want {
			t.Errorf("hit(%v, %d, %d)=%v, want %v", tc.recording, tc.x, tc.y, got, tc.want)
		}
	}
}

func TestPlacementCancelAndReplacementPreservePointer(t *testing.T) {
	r := PointRect{-1200, -200, 800, 600}
	s := recordingToolState{pointer: pointerHand, placing: true}
	if !s.place(r, -1199, -199, 96, 96) || s.placing || s.pointer != pointerHand {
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
	if s.placing || s.pointer != pointerHand || *s.sticker != retained {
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
		s := recordingToolState{pointer: pointerHand, placing: true}
		consumed, changed := s.input(tc.kind, r, tc.x, tc.y)
		if !consumed || !changed || s.placing || s.pointer != pointerHand || (s.sticker != nil) != tc.wantSticker {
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
