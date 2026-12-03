//go:build windows

package main

import (
	"math"
	"unsafe"
)

var toolbarMotion = true

func editorWaitCurrentView() editorWaitView {
	phase := recordingSessionComplete
	if captureSession != nil {
		phase = captureSession.snapshot().phase
	}
	return editorWaitPresentation(phase)
}

func readToolbarMotionPreference() bool {
	var enabled int32 = 1
	ok := call(user32.NewProc("SystemParametersInfoW"), 0x1042, 0, uintptr(unsafe.Pointer(&enabled)), 0)
	return ok == 0 || enabled != 0
}

func refreshRecordingBar(immediate bool) {
	if barWnd == 0 {
		return
	}
	call(pSetTimer, barWnd, 1, uintptr(toolbarRefreshInterval(captureStopping, toolbarMotion)), 0)
	call(pInvalidateRect, barWnd, 0, 0)
	if immediate {
		call(user32.NewProc("UpdateWindow"), barWnd)
	}
}

func paintEditorWaitToolbar(hdc uintptr, view editorWaitView, angle float64) {
	background, foreground := rgb(36, 40, 47), rgb(235, 239, 245)
	width, _ := toolbarLayout(true)
	fill(hdc, winRect{0, 0, int32(width), toolbarHeight}, background)
	const x, y, radius = 28, 28, 10
	brush := call(pSelectObject, hdc, call(gdi32.NewProc("GetStockObject"), 5))
	pen := call(pCreatePen, 0, 3, rgb(65, 74, 88))
	old := call(pSelectObject, hdc, pen)
	call(gdi32.NewProc("Ellipse"), hdc, x-radius, y-radius, x+radius, y+radius)
	call(pSelectObject, hdc, old)
	call(pDeleteObject, pen)
	pen = call(pCreatePen, 0, 3, rgb(114, 172, 245))
	old = call(pSelectObject, hdc, pen)
	point := func(a float64) (uintptr, uintptr) {
		return uintptr(x + int(math.Round(radius*math.Cos(a)))), uintptr(y + int(math.Round(radius*math.Sin(a))))
	}
	sx, sy := point(-angle)
	ex, ey := point(-angle + 1.5*math.Pi)
	call(gdi32.NewProc("Arc"), hdc, x-radius, y-radius, x+radius, y+radius, sx, sy, ex, ey)
	call(pSelectObject, hdc, old)
	call(pDeleteObject, pen)
	call(pSelectObject, hdc, brush)
	textAt(hdc, 52, 18, view.message, foreground)
	button := editorWaitCancelRect()
	if view.canCancel {
		roundedFill(hdc, button, rgb(48, 53, 62))
		toolbarIcon(hdc, toolDiscard, button.X+6, button.Y+8, foreground)
		textAt(hdc, button.X+31, 18, "取消", foreground)
	}
}

// A complete toolbar frame is committed once. No erase/resize or topmost
// changes are needed for a spinner tick, and every GDI object stays local.
func paintToolbarBuffered(target uintptr, width, height int, draw func(uintptr)) {
	if width <= 0 || height <= 0 {
		return
	}
	dc := call(gdi32.NewProc("CreateCompatibleDC"), target)
	if dc == 0 {
		draw(target)
		return
	}
	defer call(gdi32.NewProc("DeleteDC"), dc)
	bitmap := call(gdi32.NewProc("CreateCompatibleBitmap"), target, uintptr(width), uintptr(height))
	if bitmap == 0 {
		draw(target)
		return
	}
	defer call(pDeleteObject, bitmap)
	old := call(pSelectObject, dc, bitmap)
	if old == 0 || old == ^uintptr(0) {
		draw(target)
		return
	}
	defer call(pSelectObject, dc, old)
	fill(dc, winRect{0, 0, int32(width), int32(height)}, rgb(36, 40, 47))
	draw(dc)
	if call(gdi32.NewProc("BitBlt"), target, 0, 0, uintptr(width), uintptr(height), dc, 0, 0, 0x00CC0020) == 0 {
		draw(target)
	}
}
