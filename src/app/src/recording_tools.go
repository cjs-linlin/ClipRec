package main

// Tool state is local to one recording; it is never persisted as a setting.
type pointerMode uint8

const (
	pointerMouse pointerMode = iota
	pointerHand
)

type toolbarAction uint8

const (
	toolNone toolbarAction = iota
	toolStart
	toolCancel
	toolMouse
	toolHand
	toolAnnotate
	toolStop
)

type toolButton struct {
	action toolbarAction
	rect   PointRect
}

const toolbarHeight = 56

func toolbarLayout(recording bool) (int, []toolButton) {
	if !recording {
		return 240, []toolButton{{toolStart, PointRect{8, 8, 144, 40}}, {toolCancel, PointRect{160, 8, 72, 40}}}
	}
	return 354, []toolButton{
		{toolMouse, PointRect{112, 8, 36, 40}},
		{toolHand, PointRect{152, 8, 36, 40}},
		{toolAnnotate, PointRect{192, 8, 36, 40}},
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
	pointer                   pointerMode
	placing                   bool
	sticker                   *PointRect
	swallowLeft, swallowRight bool
}

func (s *recordingToolState) cancelPlacement() { s.placing = false }

func (s *recordingToolState) place(r PointRect, x, y, width, height int) bool {
	if !s.placing {
		return false
	}
	s.placing = false
	if !containsPoint(r, x, y) {
		return false
	}
	width, height = min(width, r.W), min(height, r.H)
	bounds := PointRect{
		max(r.X, min(x-width/2, r.X+r.W-width)),
		max(r.Y, min(y-height/2, r.Y+r.H-height)), width, height,
	}
	s.sticker = &bounds
	return true
}

type toolInput uint8

const (
	inputLeftDown toolInput = iota
	inputLeftUp
	inputRightDown
	inputRightUp
	inputEscape
)

// A consumed down must have its matching up consumed too, even after leaving
// placement mode. Otherwise the underlying application gets an orphaned up.
func (s *recordingToolState) input(kind toolInput, r PointRect, x, y int) (consumed, changed bool) {
	if kind == inputLeftUp && s.swallowLeft {
		s.swallowLeft = false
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
	case inputLeftDown:
		s.swallowLeft = true
		s.place(r, x, y, 96, 96)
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
