package main

import (
	"math"
	"time"
)

// Tools and annotations are local to one recording, never persisted.
type toolbarAction uint8

const (
	toolNone toolbarAction = iota
	toolStart
	toolCancel
	toolMouse
	toolAnnotate
	toolFrame
	toolPause
	toolDiscard
	toolStop
)

type annotationKind uint8

const (
	annotationArrow annotationKind = iota
	annotationFrame
)

type toolButton struct {
	action toolbarAction
	rect   PointRect
}

const toolbarHeight = 56
const minimumAnnotationFrame = 12
const minimumAnnotationArrow = 16
const recordingArrowPadding = 24

type recordingArrow struct{ X1, Y1, X2, Y2 int }

func (a recordingArrow) bounds() PointRect {
	return PointRect{min(a.X1, a.X2) - recordingArrowPadding, min(a.Y1, a.Y2) - recordingArrowPadding, absRecordingInt(a.X2-a.X1) + 2*recordingArrowPadding, absRecordingInt(a.Y2-a.Y1) + 2*recordingArrowPadding}
}
func absRecordingInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

const annotationHold = 2 * time.Second
const annotationFade = 250 * time.Millisecond

func recordingAnnotationVisual(age time.Duration) (scale float64, alpha byte, alive bool) {
	if age < 0 || age >= annotationHold+annotationFade {
		return 1, 0, false
	}
	scale = 1
	if age < 120*time.Millisecond {
		t := float64(age)/float64(120*time.Millisecond) - 1
		scale = .9 + .1*(1+2.70158*t*t*t+1.70158*t*t)
	}
	alpha = 255
	if age >= annotationHold {
		t := float64(age-annotationHold) / float64(annotationFade)
		t = t * t * (3 - 2*t)
		alpha = byte(255 * (1 - t))
	}
	return scale, alpha, true
}

func toolbarLayout(recording bool) (int, []toolButton) {
	if !recording {
		return 240, []toolButton{{toolStart, PointRect{8, 8, 144, 40}}, {toolCancel, PointRect{160, 8, 72, 40}}}
	}
	return 526, []toolButton{
		{toolMouse, PointRect{112, 8, 36, 40}},
		{toolAnnotate, PointRect{152, 8, 36, 40}},
		{toolFrame, PointRect{192, 8, 36, 40}},
		{toolPause, PointRect{244, 8, 76, 40}},
		{toolDiscard, PointRect{328, 8, 76, 40}},
		{toolStop, PointRect{420, 8, 98, 40}},
	}
}

func containsPoint(r PointRect, x, y int) bool {
	return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

func toolbarHit(recording bool, x, y int) toolbarAction {
	_, buttons := toolbarLayout(recording)
	for _, b := range buttons {
		if containsPoint(b.rect, x, y) {
			return b.action
		}
	}
	return toolNone
}

type recordingToolState struct {
	placing, dragging         bool
	annotation, stickerKind   annotationKind
	anchorX, anchorY          int
	dragRect                  PointRect
	dragArrow, stickerArrow   recordingArrow
	dragScaleX, dragScaleY    float64
	sticker                   *PointRect
	revision                  uint64
	swallowLeft, swallowRight bool
}

func (s *recordingToolState) cancelPlacement() { s.placing, s.dragging = false, false }

func (s *recordingToolState) updateDrag(r PointRect, x, y int) {
	x, y = max(r.X, min(x, r.X+r.W)), max(r.Y, min(y, r.Y+r.H))
	s.dragRect = PointRect{min(s.anchorX, x), min(s.anchorY, y), max(s.anchorX, x) - min(s.anchorX, x), max(s.anchorY, y) - min(s.anchorY, y)}
	s.dragArrow = recordingArrow{s.anchorX, s.anchorY, x, y}
}

func (s *recordingToolState) validDrag() bool {
	sx, sy := s.dragScaleX, s.dragScaleY
	if sx <= 0 {
		sx = 1
	}
	if sy <= 0 {
		sy = 1
	}
	if s.annotation == annotationArrow {
		return math.Hypot(float64(s.dragArrow.X2-s.dragArrow.X1)*sx, float64(s.dragArrow.Y2-s.dragArrow.Y1)*sy) >= minimumAnnotationArrow
	}
	return float64(s.dragRect.W)*sx >= minimumAnnotationFrame && float64(s.dragRect.H)*sy >= minimumAnnotationFrame
}

type toolInput uint8

const (
	inputLeftDown toolInput = iota
	inputLeftUp
	inputRightDown
	inputRightUp
	inputEscape
	inputMove
)

// Every consumed down retains ownership of its up, even after Esc/Stop.
func (s *recordingToolState) input(kind toolInput, r PointRect, x, y int) (consumed, changed bool) {
	if kind == inputLeftUp && s.swallowLeft {
		s.swallowLeft = false
		if s.dragging {
			s.updateDrag(r, x, y)
			s.cancelPlacement()
			if s.validDrag() {
				bounds := s.dragRect
				if s.annotation == annotationArrow {
					bounds = s.dragArrow.bounds()
				}
				s.sticker, s.stickerKind, s.stickerArrow = &bounds, s.annotation, s.dragArrow
				s.revision++
			}
			return true, true
		}
		return true, false
	}
	if kind == inputRightUp && s.swallowRight {
		s.swallowRight = false
		return true, false
	}
	if !s.placing {
		return false, false
	}
	switch kind {
	case inputMove:
		if s.dragging {
			old := s.dragRect
			s.updateDrag(r, x, y)
			// Keep native cursor movement/hover. Only annotation button gestures
			// are consumed; blocking WH_MOUSE_LL moves would freeze the cursor.
			return false, old != s.dragRect
		}
	case inputLeftDown:
		s.swallowLeft = true
		if containsPoint(r, x, y) {
			s.anchorX, s.anchorY, s.dragging = x, y, true
			s.updateDrag(r, x, y)
		} else {
			s.cancelPlacement()
		}
		return true, true
	case inputRightDown:
		s.swallowRight = true
		s.cancelPlacement()
		return true, true
	case inputEscape:
		s.cancelPlacement()
		return true, true
	}
	return false, false
}
