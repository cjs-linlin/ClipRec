//go:build windows

package main

import (
	"fmt"
	"log"
	"runtime"
	"syscall"
	"unsafe"
)

const (
	WM_RECORD_TOOLS       = WM_APP + 9
	WM_CURSOR_GUARD_EXIT  = WM_APP + 10
	WM_CURSOR_GUARD_READY = WM_APP + 11
	WS_EX_NOACTIVATE      = 0x08000000
)

type recordingToolRuntime struct {
	active         bool
	mouseHook      uintptr
	stickerWnd     uintptr
	displayed      *PointRect
	escapeConsumed bool
	handPending    bool
}

var recordTools recordingToolRuntime
var stickerClassRegistered bool
var recordMouseCallback = syscall.NewCallback(recordingMouseHook)

func beginRecordingTools() error {
	// A previous recording may still be draining the up of a consumed click.
	left, right := toolbarState.swallowLeft, toolbarState.swallowRight
	toolbarState = recordingToolState{swallowLeft: left, swallowRight: right}
	recordTools.active = true
	if recordTools.mouseHook == 0 {
		recordTools.mouseHook = call(pSetWindowsHookEx, 14, recordMouseCallback, call(pGetModuleHandle, 0), 0)
	}
	if recordTools.mouseHook == 0 {
		recordTools.active = false
		return fmt.Errorf("录制标注鼠标监听启动失败")
	}
	return nil
}

func cleanupRecordingTools() {
	recordTools.active = false
	recordTools.handPending = false
	toolbarState.cancelPlacement()
	drainRecordingMouseHook()
	if recordTools.stickerWnd != 0 {
		call(pDestroyWindow, recordTools.stickerWnd)
		recordTools.stickerWnd = 0
	}
	recordTools.displayed = nil
	toolbarState.sticker = nil
	if err := recordCursor.reset(recordCursorAPI()); err != nil {
		log.Printf("restore system cursors: %v", err)
		cursorRecoveryNeeded = true
		setCursorRecoveryTimer(true)
	} else {
		cursorRecoveryNeeded = false
		setCursorRecoveryTimer(false)
		toolbarState.pointer = pointerMouse
	}
}

func drainRecordingMouseHook() {
	// Keep only the pending release filter alive after stop/early FFmpeg exit.
	// The following up is consumed before the hook is finally removed.
	if !recordTools.active && !toolbarState.swallowLeft && !toolbarState.swallowRight && recordTools.mouseHook != 0 {
		call(pUnhookWindowsHookEx, recordTools.mouseHook)
		recordTools.mouseHook = 0
	}
}

func recordingToolbarAction(action toolbarAction) {
	if !recordTools.active || captureStarting || captureStopping {
		return
	}
	var err error
	switch action {
	case toolMouse:
		recordTools.handPending = false
		toolbarState.cancelPlacement()
		err = recordCursor.reset(recordCursorAPI())
		if err == nil {
			toolbarState.pointer = pointerMouse
		}
	case toolHand:
		toolbarState.cancelPlacement()
		recordTools.handPending = true
		if cursorGuard.process == 0 {
			prepareCursorGuard()
		} else {
			pumpCursorRecovery()
		}
	case toolAnnotate:
		recordTools.handPending = false
		toolbarState.placing = !toolbarState.placing
	}
	if err != nil {
		if recordCursor.dirty {
			cursorRecoveryNeeded = true
			setCursorRecoveryTimer(true)
		}
		msgbox(err.Error())
	}
	refreshRecordingTools()
}

// Low-level hooks run on the installing UI thread. They only update small
// state and post a message: PNG decoding/window allocation never block a hook.
func recordingMouseHook(code int, wparam, lparam uintptr) uintptr {
	if code >= 0 {
		kind, release := inputLeftUp, uint32(wparam) == WM_LBUTTONUP
		if uint32(wparam) == WM_RBUTTONUP {
			kind, release = inputRightUp, true
		}
		if release {
			consumed, _ := toolbarState.input(kind, selected, 0, 0)
			if consumed {
				markG1RecordingInputConsumed(wparam, lparam)
				if !recordTools.active {
					call(pPostMessage, hostWnd, WM_RECORD_TOOLS, 0, 0)
				}
				return 1
			}
		}
	}
	if code >= 0 && recordTools.active {
		var kind toolInput
		switch uint32(wparam) {
		case WM_LBUTTONDOWN:
			kind = inputLeftDown
		case WM_LBUTTONUP:
			kind = inputLeftUp
		case 0x0204:
			kind = inputRightDown
		case WM_RBUTTONUP:
			kind = inputRightUp
		default:
			return call(pCallNextHookEx, 0, uintptr(code), wparam, lparam)
		}
		point := *(*winPoint)(unsafe.Pointer(lparam)) // MSLLHOOKSTRUCT begins with POINT.
		// Toolbar buttons remain usable while placing, including Stop. Their
		// own action cancels/toggles placement; other outside clicks cancel once.
		var bar winRect
		onBar := barWnd != 0 && call(user32.NewProc("GetWindowRect"), barWnd, uintptr(unsafe.Pointer(&bar))) != 0 &&
			int(point.X) >= int(bar.Left) && int(point.X) < int(bar.Right) && int(point.Y) >= int(bar.Top) && int(point.Y) < int(bar.Bottom)
		if onBar && kind == inputLeftDown && !toolbarState.swallowLeft {
			if toolbarHit(true, int(point.X)-int(bar.Left), int(point.Y)-int(bar.Top)) == toolNone {
				toolbarState.cancelPlacement()
				call(pPostMessage, hostWnd, WM_RECORD_TOOLS, 0, 0)
			}
			return call(pCallNextHookEx, 0, uintptr(code), wparam, lparam)
		}
		consumed, changed := toolbarState.input(kind, selected, int(point.X), int(point.Y))
		if changed {
			call(pPostMessage, hostWnd, WM_RECORD_TOOLS, 0, 0)
		}
		if consumed {
			markG1RecordingInputConsumed(wparam, lparam)
			return 1
		}
	}
	return call(pCallNextHookEx, 0, uintptr(code), wparam, lparam)
}

func recordingToolKey(key uint32, down, up bool) bool {
	if key != 0x1b {
		return false
	}
	if up && recordTools.escapeConsumed {
		recordTools.escapeConsumed = false
		return true
	}
	if down && recordTools.escapeConsumed {
		return true
	}
	if down && recordTools.active {
		consumed, changed := toolbarState.input(inputEscape, selected, 0, 0)
		if consumed {
			recordTools.escapeConsumed = true
		}
		if changed {
			call(pPostMessage, hostWnd, WM_RECORD_TOOLS, 0, 0)
		}
		return consumed
	}
	return false
}

func refreshRecordingTools() {
	drainRecordingMouseHook()
	if recordTools.active && toolbarState.sticker != nil &&
		(recordTools.displayed == nil || *recordTools.displayed != *toolbarState.sticker) {
		bounds := *toolbarState.sticker
		if err := showRecordingSticker(bounds); err != nil {
			toolbarState.sticker = recordTools.displayed
			msgbox("标注显示失败：" + err.Error())
		} else {
			recordTools.displayed = &bounds
		}
	}
	if barWnd != 0 {
		call(pInvalidateRect, barWnd, 0, 0)
	}
}

func stickerWndProc(hwnd uintptr, message uint32, wparam, lparam uintptr) uintptr {
	switch message {
	case 0x0084:
		return ^uintptr(0) // HTTRANSPARENT
	case 0x0021:
		return 3 // MA_NOACTIVATE
	case WM_CLOSE:
		call(pDestroyWindow, hwnd)
		return 0
	}
	return call(pDefWindowProc, hwnd, uintptr(message), wparam, lparam)
}

type bitmapInfoHeader struct {
	Size                         uint32
	Width, Height                int32
	Planes, BitCount             uint16
	Compression, SizeImage       uint32
	XPelsPerMeter, YPelsPerMeter int32
	ClrUsed, ClrImportant        uint32
}

func showRecordingSticker(bounds PointRect) error {
	pixels, err := arrowPixels(bounds.W, bounds.H)
	if err != nil {
		return err
	}
	if !stickerClassRegistered {
		registerWndClass("ClipRecStickerV01", syscall.NewCallback(stickerWndProc))
		stickerClassRegistered = true
	}
	created := false
	if recordTools.stickerWnd == 0 {
		recordTools.stickerWnd = createWnd("ClipRecStickerV01", WS_EX_TOPMOST|WS_EX_TOOLWINDOW|WS_EX_LAYERED|WS_EX_TRANSPARENT|WS_EX_NOACTIVATE,
			WS_POPUP, bounds.X, bounds.Y, bounds.W, bounds.H, 0)
		if recordTools.stickerWnd == 0 {
			return fmt.Errorf("无法创建透明悬浮窗口")
		}
		created = true
	}
	if err := updateStickerPixels(recordTools.stickerWnd, bounds, pixels); err != nil {
		if created {
			call(pDestroyWindow, recordTools.stickerWnd)
			recordTools.stickerWnd = 0
		}
		return err
	}
	// Intentionally NOT WDA_EXCLUDEFROMCAPTURE. FFmpeg captures this desktop
	// window naturally; the toolbar keeps its separate capture exclusion.
	call(pSetWindowPos, recordTools.stickerWnd, HWND_TOPMOST, uintptr(bounds.X), uintptr(bounds.Y), uintptr(bounds.W), uintptr(bounds.H), 0x0010|0x0040)
	recordingPreviewStackEffect(recordTools.stickerWnd)
	return nil
}

func updateStickerPixels(hwnd uintptr, bounds PointRect, pixels []byte) error {
	if bounds.W <= 0 || bounds.H <= 0 || len(pixels) != bounds.W*bounds.H*4 {
		return fmt.Errorf("标注像素尺寸无效")
	}
	dc := call(gdi32.NewProc("CreateCompatibleDC"), 0)
	if dc == 0 {
		return fmt.Errorf("无法创建标注画布")
	}
	defer call(gdi32.NewProc("DeleteDC"), dc)
	header := bitmapInfoHeader{Size: 40, Width: int32(bounds.W), Height: -int32(bounds.H), Planes: 1, BitCount: 32}
	var bits uintptr
	bitmap := call(gdi32.NewProc("CreateDIBSection"), dc, uintptr(unsafe.Pointer(&header)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bitmap == 0 || bits == 0 {
		return fmt.Errorf("无法创建透明像素缓冲区")
	}
	defer call(pDeleteObject, bitmap)
	old := call(pSelectObject, dc, bitmap)
	defer call(pSelectObject, dc, old)
	copy(unsafe.Slice((*byte)(unsafe.Pointer(bits)), len(pixels)), pixels)
	destination, source := winPoint{int32(bounds.X), int32(bounds.Y)}, winPoint{}
	size := winPoint{int32(bounds.W), int32(bounds.H)}
	blend := [4]byte{0, 0, 255, 1} // AC_SRC_OVER, full opacity, AC_SRC_ALPHA.
	ok := call(user32.NewProc("UpdateLayeredWindow"), hwnd, 0, uintptr(unsafe.Pointer(&destination)), uintptr(unsafe.Pointer(&size)), dc,
		uintptr(unsafe.Pointer(&source)), 0, uintptr(unsafe.Pointer(&blend)), 2)
	runtime.KeepAlive(pixels)
	if ok == 0 {
		return fmt.Errorf("透明标注绘制失败：%v", syscall.GetLastError())
	}
	return nil
}
