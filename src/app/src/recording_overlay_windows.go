//go:build windows

package main

import (
	"fmt"
	"log"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

const (
	WM_RECORD_TOOLS          = WM_APP + 9
	WM_CURSOR_GUARD_EXIT     = WM_APP + 10
	WM_CURSOR_GUARD_READY    = WM_APP + 11
	WS_EX_NOACTIVATE         = 0x08000000
	recordingAnnotationTimer = 5
)

type recordingToolRuntime struct {
	active         bool
	mouseHook      uintptr
	stickerWnd     uintptr
	displayed      *PointRect
	escapeConsumed bool
	pointerPending bool
	revision       uint64
	born           time.Time
	kind           annotationKind
	alpha          byte
	arrow          recordingArrow
	surface        rpDIB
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
	recordTools.pointerPending = true
	if cursorGuard.process == 0 {
		prepareCursorGuard()
	} else {
		pumpCursorRecovery()
	}
	return nil
}

func cleanupRecordingTools() {
	recordTools.active = false
	recordTools.pointerPending = false
	if hostWnd != 0 {
		call(pKillTimer, hostWnd, recordingAnnotationTimer)
	}
	toolbarState.cancelPlacement()
	drainRecordingMouseHook()
	if recordTools.stickerWnd != 0 {
		call(pDestroyWindow, recordTools.stickerWnd)
		recordTools.stickerWnd = 0
	}
	recordTools.displayed = nil
	recordTools.surface.close()
	recordTools.surface = rpDIB{}
	toolbarState.sticker = nil
	if err := recordCursor.reset(recordCursorAPI()); err != nil {
		log.Printf("restore system cursors: %v", err)
		cursorRecoveryNeeded = true
		setCursorRecoveryTimer(true)
	} else {
		cursorRecoveryNeeded = false
		setCursorRecoveryTimer(false)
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
	switch action {
	case toolMouse:
		toolbarState.cancelPlacement()
	case toolAnnotate, toolFrame:
		kind := annotationArrow
		if action == toolFrame {
			kind = annotationFrame
		}
		toggleOff := toolbarState.placing && toolbarState.annotation == kind
		toolbarState.cancelPlacement()
		toolbarState.placing, toolbarState.annotation = !toggleOff, kind
	}
	refreshRecordingTools()
}

// Low-level hooks run on the installing UI thread. They only update small
// state and post a message: PNG decoding/window allocation never block a hook.
func recordingMouseHook(code int, wparam, lparam uintptr) uintptr {
	if recordTools.active {
		syncRecordingAnnotationScale()
	}
	if code >= 0 {
		kind, release := inputLeftUp, uint32(wparam) == WM_LBUTTONUP
		if uint32(wparam) == WM_RBUTTONUP {
			kind, release = inputRightUp, true
		}
		if release {
			point := *(*winPoint)(unsafe.Pointer(lparam))
			consumed, changed := toolbarState.input(kind, selected, int(point.X), int(point.Y))
			if consumed {
				markG1RecordingInputConsumed(wparam, lparam)
				if changed || !recordTools.active {
					call(pPostMessage, hostWnd, WM_RECORD_TOOLS, 0, 0)
				}
				return 1
			}
		}
	}
	if code >= 0 && recordTools.active {
		var kind toolInput
		switch uint32(wparam) {
		case 0x0200:
			kind = inputMove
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
		if kind == inputLeftDown && toolbarState.placing {
			// POINT is source-screen input, not the already-scaled visible
			// cursor position. Store source endpoints once, then let the live
			// layer apply the same forward transform to cursor and annotation.
		}
		consumed, changed := toolbarState.input(kind, selected, int(point.X), int(point.Y))
		if changed && kind != inputMove {
			call(pPostMessage, hostWnd, WM_RECORD_TOOLS, 0, 0)
		}
		if consumed {
			markG1RecordingInputConsumed(wparam, lparam)
			return 1
		}
	}
	return call(pCallNextHookEx, 0, uintptr(code), wparam, lparam)
}

func syncRecordingAnnotationScale() {
	toolbarState.dragScaleX, toolbarState.dragScaleY = 1, 1
	if view := presentedRecordingView.Load(); view != nil && view.Region == selected {
		toolbarState.dragScaleX, toolbarState.dragScaleY = view.View.SX, view.View.SY
	}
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
	animateRecordingAnnotations(time.Now())
	if barWnd != 0 {
		call(pInvalidateRect, barWnd, 0, 0)
	}
}

func animateRecordingAnnotations(now time.Time) {
	syncRecordingAnnotationScale()
	if toolbarState.revision != recordTools.revision {
		recordTools.revision, recordTools.born = toolbarState.revision, now
	}
	var bounds PointRect
	arrow := toolbarState.stickerArrow
	kind, alpha, visible := toolbarState.stickerKind, byte(255), false
	if toolbarState.sticker != nil {
		_, a, alive := recordingAnnotationVisual(now.Sub(recordTools.born))
		if !alive {
			toolbarState.sticker = nil
		} else {
			bounds, alpha, visible = *toolbarState.sticker, a, true
		}
	}
	if toolbarState.dragging {
		bounds, kind, alpha, arrow = toolbarState.dragRect, toolbarState.annotation, 255, toolbarState.dragArrow
		if kind == annotationArrow {
			bounds = arrow.bounds()
		}
		visible = toolbarState.validDrag()
	}
	visible = visible && recordTools.active
	if visible {
		if kind == annotationFrame {
			bounds = PointRect{bounds.X - recordingFramePadding, bounds.Y - recordingFramePadding, bounds.W + 2*recordingFramePadding, bounds.H + 2*recordingFramePadding}
		}
		var err error
		if recordTools.displayed == nil || *recordTools.displayed != bounds || recordTools.kind != kind || (kind == annotationArrow && recordTools.arrow != arrow) {
			err = showRecordingAnnotation(bounds, kind, arrow, alpha)
			if err == nil {
				recordTools.displayed, recordTools.kind, recordTools.alpha = &bounds, kind, alpha
				recordTools.arrow = arrow
			}
		} else if recordTools.alpha != alpha {
			err = setRecordingStickerOpacity(recordTools.stickerWnd, alpha)
			if err == nil {
				recordTools.alpha = alpha
			}
		}
		if err != nil {
			log.Printf("recording annotation: %v", err)
			toolbarState.sticker = nil
			toolbarState.cancelPlacement()
			visible = false
		}
	}
	if !visible {
		if recordTools.stickerWnd != 0 {
			call(pShowWindow, recordTools.stickerWnd, SW_HIDE)
		}
		recordTools.displayed = nil
	}
	if hostWnd != 0 {
		if recordTools.active && (toolbarState.sticker != nil || toolbarState.dragging) {
			call(pSetTimer, hostWnd, recordingAnnotationTimer, 16, 0)
		} else {
			call(pKillTimer, hostWnd, recordingAnnotationTimer)
		}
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

func showRecordingAnnotation(bounds PointRect, kind annotationKind, arrow recordingArrow, alpha byte) error {
	var pixels []byte
	var err error
	if kind == annotationFrame {
		pixels = recordingFramePixels(bounds.W, bounds.H)
	} else {
		pixels, err = draggedArrowPixels(bounds, arrow)
	}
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
	if err := uploadRecordingAnnotation(&recordTools.surface, recordTools.stickerWnd, bounds, pixels, alpha); err != nil {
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
	return updateStickerPixelsAlpha(hwnd, bounds, pixels, 255)
}

func setRecordingStickerOpacity(hwnd uintptr, alpha byte) error {
	blend := [4]byte{0, 0, alpha, 1}
	source := winPoint{}
	// Retain the source DIB: ULW_ALPHA requires a non-null source DC. This
	// changes opacity without allocating/rasterizing another video-sized frame.
	if recordTools.surface.dc == 0 || call(user32.NewProc("UpdateLayeredWindow"), hwnd, 0, 0, 0, recordTools.surface.dc, uintptr(unsafe.Pointer(&source)), 0, uintptr(unsafe.Pointer(&blend)), 2) == 0 {
		return fmt.Errorf("标注透明度更新失败：%v", syscall.GetLastError())
	}
	return nil
}

func updateStickerPixelsAlpha(hwnd uintptr, bounds PointRect, pixels []byte, alpha byte) error {
	var surface rpDIB
	defer surface.close()
	return uploadRecordingAnnotation(&surface, hwnd, bounds, pixels, alpha)
}

func uploadRecordingAnnotation(surface *rpDIB, hwnd uintptr, bounds PointRect, pixels []byte, alpha byte) error {
	if bounds.W <= 0 || bounds.H <= 0 || len(pixels) != bounds.W*bounds.H*4 {
		return fmt.Errorf("标注像素尺寸无效")
	}
	if surface.w != bounds.W || surface.h != bounds.H || surface.dc == 0 || surface.bitmap == 0 || surface.bits == 0 {
		surface.close()
		*surface = rpDIB{}
		if err := surface.create(bounds.W, bounds.H); err != nil {
			surface.close()
			*surface = rpDIB{}
			return err
		}
	}
	rpG("GdiFlush")
	copy(surface.pixels(), pixels)
	destination, source := winPoint{int32(bounds.X), int32(bounds.Y)}, winPoint{}
	size := winPoint{int32(bounds.W), int32(bounds.H)}
	blend := [4]byte{0, 0, alpha, 1} // AC_SRC_OVER, constant opacity, AC_SRC_ALPHA.
	ok := call(user32.NewProc("UpdateLayeredWindow"), hwnd, 0, uintptr(unsafe.Pointer(&destination)), uintptr(unsafe.Pointer(&size)), surface.dc,
		uintptr(unsafe.Pointer(&source)), 0, uintptr(unsafe.Pointer(&blend)), 2)
	runtime.KeepAlive(pixels)
	if ok == 0 {
		return fmt.Errorf("透明标注绘制失败：%v", syscall.GetLastError())
	}
	return nil
}
