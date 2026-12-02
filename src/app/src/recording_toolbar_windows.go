//go:build windows

package main

import (
	"fmt"
	"syscall"
	"unsafe"
)

var toolbarState recordingToolState

var recordingToolbarClockRect = winRect{8, 8, 100, 48}

// A fixed-width clock cell never moves adjacent controls. Only this cell is
// redrawn when a whole second changes; the rest of the toolbar stays cached.
func paintRecordingClock(hdc uintptr) {
	fill(hdc, recordingToolbarClockRect, rgb(36, 40, 47))
	foreground := rgb(235, 239, 245)
	if captureStopping {
		textAt(hdc, 12, 18, "处理中…", foreground)
		return
	}
	if captureStarting {
		textAt(hdc, 12, 18, "启动中…", foreground)
		return
	}
	roundedFill(hdc, PointRect{14, 25, 6, 6}, rgb(242, 98, 115))
	height := int32(-14)
	font := call(gdi32.NewProc("CreateFontW"), uintptr(height), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(utf("Consolas"))))
	if font != 0 {
		old := call(pSelectObject, hdc, font)
		defer func() { call(pSelectObject, hdc, old); call(pDeleteObject, font) }()
	}
	seconds := int(recordingElapsed().Seconds())
	value := fmt.Sprintf("%02d:%02d", seconds/60, seconds%60)
	text := syscall.StringToUTF16(value)
	cell := winRect{28, 8, 100, 48}
	call(pSetBkMode, hdc, 1)
	call(pSetTextColor, hdc, foreground)
	call(user32.NewProc("DrawTextW"), hdc, uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)-1), uintptr(unsafe.Pointer(&cell)), 0x20|0x4|0x800)
}

func shapeToolbar(hwnd uintptr, width, height int) {
	region := call(gdi32.NewProc("CreateRoundRectRgn"), 0, 0, uintptr(width+1), uintptr(height+1), 16, 16)
	if region != 0 && call(user32.NewProc("SetWindowRgn"), hwnd, region, 1) == 0 {
		call(pDeleteObject, region) // On success Windows owns the region.
	}
}

func roundedFill(hdc uintptr, r PointRect, color uintptr) {
	brush := call(pCreateSolidBrush, color)
	pen := call(pCreatePen, 0, 1, color)
	oldBrush := call(pSelectObject, hdc, brush)
	oldPen := call(pSelectObject, hdc, pen)
	call(gdi32.NewProc("RoundRect"), hdc, uintptr(r.X), uintptr(r.Y), uintptr(r.X+r.W), uintptr(r.Y+r.H), 10, 10)
	call(pSelectObject, hdc, oldPen)
	call(pSelectObject, hdc, oldBrush)
	call(pDeleteObject, pen)
	call(pDeleteObject, brush)
}

func iconLine(hdc uintptr, x, y int, points []winPoint, color uintptr) {
	pen := call(pCreatePen, 0, 2, color)
	old := call(pSelectObject, hdc, pen)
	for i, p := range points {
		proc := gdi32.NewProc("LineTo")
		if i == 0 {
			proc = gdi32.NewProc("MoveToEx")
		}
		call(proc, hdc, uintptr(x+int(p.X)), uintptr(y+int(p.Y)), 0)
	}
	call(pSelectObject, hdc, old)
	call(pDeleteObject, pen)
}

func toolbarIcon(hdc uintptr, action toolbarAction, x, y int, color uintptr) {
	switch action {
	case toolMouse:
		iconLine(hdc, x, y, []winPoint{{3, 2}, {3, 21}, {8, 16}, {12, 23}, {15, 21}, {11, 15}, {18, 15}, {3, 2}}, color)
	case toolFrame:
		pen := call(pCreatePen, 0, 2, color)
		old := call(pSelectObject, hdc, pen)
		brush := call(pSelectObject, hdc, call(gdi32.NewProc("GetStockObject"), 5))
		call(gdi32.NewProc("RoundRect"), hdc, uintptr(x+3), uintptr(y+4), uintptr(x+21), uintptr(y+21), 5, 5)
		call(pSelectObject, hdc, brush)
		call(pSelectObject, hdc, old)
		call(pDeleteObject, pen)
	case toolAnnotate:
		iconLine(hdc, x, y, []winPoint{{5, 19}, {19, 5}}, color)
		iconLine(hdc, x, y, []winPoint{{8, 5}, {19, 5}, {19, 16}}, color)
	case toolCancel, toolDiscard:
		iconLine(hdc, x, y, []winPoint{{5, 6}, {17, 18}}, color)
		iconLine(hdc, x, y, []winPoint{{17, 6}, {5, 18}}, color)
	case toolPause:
		if recordingCapturePaused() && !recordingCaptureBusy() {
			iconLine(hdc, x, y, []winPoint{{6, 4}, {19, 12}, {6, 20}, {6, 4}}, color)
		} else {
			fill(hdc, winRect{int32(x + 5), int32(y + 5), int32(x + 9), int32(y + 20)}, color)
			fill(hdc, winRect{int32(x + 15), int32(y + 5), int32(x + 19), int32(y + 20)}, color)
		}
	case toolStart:
		pen := call(pCreatePen, 0, 2, color)
		old := call(pSelectObject, hdc, pen)
		brush := call(pSelectObject, hdc, call(gdi32.NewProc("GetStockObject"), 5))
		call(gdi32.NewProc("Ellipse"), hdc, uintptr(x+5), uintptr(y+5), uintptr(x+19), uintptr(y+19))
		call(pSelectObject, hdc, brush)
		call(pSelectObject, hdc, old)
		call(pDeleteObject, pen)
	case toolStop:
		fill(hdc, winRect{int32(x + 6), int32(y + 6), int32(x + 18), int32(y + 18)}, color)
	}
}

func paintRecordingToolbar(hdc uintptr, recording bool) {
	width, buttons := toolbarLayout(recording)
	background := rgb(36, 40, 47)
	fill(hdc, winRect{0, 0, int32(width), toolbarHeight}, background)
	height := int32(-14)
	font := call(gdi32.NewProc("CreateFontW"), uintptr(height), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(utf("Microsoft YaHei UI"))))
	if font != 0 {
		old := call(pSelectObject, hdc, font)
		defer func() { call(pSelectObject, hdc, old); call(pDeleteObject, font) }()
	}
	foreground := rgb(235, 239, 245)
	if recording {
		paintRecordingClock(hdc)
		fill(hdc, winRect{103, 14, 104, 42}, rgb(64, 71, 82))
		fill(hdc, winRect{237, 14, 238, 42}, rgb(64, 71, 82))
		fill(hdc, winRect{411, 14, 412, 42}, rgb(64, 71, 82))
	}
	for _, b := range buttons {
		color := rgb(48, 53, 62)
		if b.action == toolStart || b.action == toolStop {
			color = rgb(197, 61, 76)
		} else if b.action == toolPause && recordingCapturePaused() {
			color = rgb(112, 83, 32)
		} else if (b.action == toolMouse && !toolbarState.placing) ||
			(b.action == toolAnnotate && toolbarState.placing && toolbarState.annotation == annotationArrow) ||
			(b.action == toolFrame && toolbarState.placing && toolbarState.annotation == annotationFrame) {
			color = rgb(45, 78, 116)
		}
		roundedFill(hdc, b.rect, color)
		iconX := b.rect.X + 6
		if b.action == toolStart || b.action == toolStop {
			iconX = b.rect.X + 10
		}
		toolbarIcon(hdc, b.action, iconX, b.rect.Y+8, foreground)
		switch b.action {
		case toolStart:
			textAt(hdc, b.rect.X+40, 18, "开始录制", foreground)
		case toolCancel, toolDiscard:
			textAt(hdc, b.rect.X+31, 18, "取消", foreground)
		case toolPause:
			label := "暂停"
			if recordingCapturePaused() && !recordingCaptureBusy() {
				label = "继续"
			}
			textAt(hdc, b.rect.X+33, 18, label, foreground)
		case toolStop:
			label := "停止"
			if captureStopRequested {
				label = "停止中"
			}
			textAt(hdc, b.rect.X+40, 18, label, foreground)
		}
	}
}
