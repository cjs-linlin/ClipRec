package main

import "time"

// Tools and annotations are local to one recording, never persisted.
type toolbarAction uint8

const (
	toolNone toolbarAction = iota
	toolStart
	toolCancel
	toolMouse
	toolAnnotate
	toolFrame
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
	return 354, []toolButton{
		{toolMouse, PointRect{112, 8, 36, 40}},
		{toolAnnotate, PointRect{152, 8, 36, 40}},
		{toolFrame, PointRect{192, 8, 36, 40}},
		{toolStop, PointRect{248, 8, 98, 40}},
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
	sticker                   *PointRect
	revision                  uint64
	swallowLeft, swallowRight bool
}

func (s *recordingToolState) cancelPlacement() { s.placing, s.dragging = false, false }

func (s *recordingToolState) place(r PointRect, x, y, width, height int) bool {
	if !s.placing {
		return false
	}
	s.cancelPlacement()
	if !containsPoint(r, x, y) {
		return false
	}
	width, height = min(width, r.W), min(height, r.H)
	bounds := PointRect{max(r.X, min(x-width/2, r.X+r.W-width)), max(r.Y, min(y-height/2, r.Y+r.H-height)), width, height}
	s.sticker, s.stickerKind = &bounds, annotationArrow
	s.revision++
	return true
}

func (s *recordingToolState) updateDrag(r PointRect, x, y int) {
	x, y = max(r.X, min(x, r.X+r.W)), max(r.Y, min(y, r.Y+r.H))
	s.dragRect = PointRect{min(s.anchorX, x), min(s.anchorY, y), max(s.anchorX, x) - min(s.anchorX, x), max(s.anchorY, y) - min(s.anchorY, y)}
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
			if s.dragRect.W >= minimumAnnotationFrame && s.dragRect.H >= minimumAnnotationFrame {
				bounds := s.dragRect
				s.sticker, s.stickerKind = &bounds, annotationFrame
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
		if s.annotation == annotationFrame && containsPoint(r, x, y) {
			s.anchorX, s.anchorY, s.dragging = x, y, true
			s.updateDrag(r, x, y)
		} else if s.annotation == annotationFrame {
			s.cancelPlacement()
		} else {
			s.place(r, x, y, 96, 96)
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
