//go:build windows

package main

import (
	"fmt"
	"hash/fnv"
	"log"
	"math"
	"os"
	"syscall"
	"unsafe"
)

const selectionToolbarStyles = WS_EX_LAYERED | WS_EX_NOACTIVATE | WS_EX_TOOLWINDOW | WS_EX_TOPMOST

// UI-thread owned. Creation and the first GDI rasterization happen while the
// user is selecting, never between releasing the mouse and showing the bar.
var selectionToolbarSurface rpDIB
var selectionToolbarVisible bool

// Layered windows publish pixels through UpdateLayeredWindow, independently
// of whether Windows supplies a WM_PAINT DC. All callers are on the UI owner.
var recordingToolbarPresenter = presentToolbar

func refreshRecordingToolbar() {
	if barWnd == 0 {
		return
	}
	recording := false
	if app != nil {
		app.mu.RLock()
		recording = app.recording
		app.mu.RUnlock()
	}
	if err := recordingToolbarPresenter(recording || captureStopping); err != nil {
		log.Printf("toolbar state publication: %v", err)
	}
}

type selectionToolbarVisual struct {
	recording, launcher, starting, stopping, paused, busy, placing bool
	annotation                                                     annotationKind
}
type selectionToolbarPaintCache struct {
	valid  bool
	bounds PointRect
	visual selectionToolbarVisual
	second int
}

var selectionToolbarCache selectionToolbarPaintCache
var selectionToolbarLayout struct {
	valid               bool
	selection, virtual  PointRect
	recording, launcher bool
	bounds              PointRect
}

func toolbarRenderPlan(cache selectionToolbarPaintCache, bounds PointRect, visual selectionToolbarVisual, second int) (full, clock, moved bool) {
	moved = !cache.valid || cache.bounds != bounds
	full = !cache.valid || cache.visual != visual || cache.bounds.W != bounds.W || cache.bounds.H != bounds.H
	clock = !full && visual.recording && cache.second != second
	return
}

func ensureToolbarWindow() error {
	if barWnd != 0 {
		return nil
	}
	width, _ := toolbarLayout(false)
	barWnd = createWnd("ClipRecOverlayV02", selectionToolbarStyles, WS_POPUP, 0, 0, width, toolbarHeight, 0)
	if barWnd == 0 {
		return fmt.Errorf("预创建录制操作栏失败：%v", syscall.GetLastError())
	}
	selectionToolbarVisible = false
	call(pSetWindowDisplayAffinity, barWnd, WDA_EXCLUDEFROMCAPTURE)
	if err := renderToolbarSurface(&selectionToolbarSurface, false, false, width, toolbarHeight); err != nil {
		call(pDestroyWindow, barWnd)
		barWnd = 0
		destroyToolbarSurface()
		return err
	}
	return nil
}

func destroyToolbarSurface() {
	selectionToolbarSurface.close()
	selectionToolbarVisible = false
	selectionToolbarCache = selectionToolbarPaintCache{}
	selectionToolbarLayout.valid = false
}

// Work-area coordinates are physical pixels, just like the PMv2 selection.
// Prefer below the selection, then above, finally inside a full-height region.
func placeSelectionToolbar(selection, work PointRect, width, height int) PointRect {
	x := selection.X + selection.W/2 - width/2
	x = max(work.X, min(x, work.X+max(0, work.W-width)))
	y := selection.Y + selection.H + 12
	if y+height > work.Y+work.H {
		y = selection.Y - height - 12
	}
	if y < work.Y {
		y = selection.Y + 12
	}
	y = max(work.Y, min(y, work.Y+max(0, work.H-height)))
	return PointRect{x, y, width, height}
}

type selectionToolbarMonitorInfo struct {
	Size          uint32
	Monitor, Work winRect
	Flags         uint32
}

func selectionToolbarWorkArea(selection PointRect) PointRect {
	work := PointRect{vsx, vsy, vsw, vsh}
	rect := winRect{int32(selection.X), int32(selection.Y), int32(selection.X + selection.W), int32(selection.Y + selection.H)}
	monitor := call(user32.NewProc("MonitorFromRect"), uintptr(unsafe.Pointer(&rect)), 2) // nearest/largest intersection
	if monitor != 0 {
		info := selectionToolbarMonitorInfo{Size: uint32(unsafe.Sizeof(selectionToolbarMonitorInfo{}))}
		if call(user32.NewProc("GetMonitorInfoW"), monitor, uintptr(unsafe.Pointer(&info))) != 0 {
			candidate := PointRect{int(info.Work.Left), int(info.Work.Top), int(info.Work.Right - info.Work.Left), int(info.Work.Bottom - info.Work.Top)}
			// Keep placement inside the current virtual desktop as well. This
			// also handles a monitor disappearing between selection and release.
			candidate = intersectRecordingVisual(candidate, work)
			if candidate.W > 0 && candidate.H > 0 {
				work = candidate
			}
		}
	}
	return work
}

func selectionToolbarBounds(recording bool) PointRect {
	virtual := PointRect{vsx, vsy, vsw, vsh}
	if selectionToolbarLayout.valid && selectionToolbarLayout.selection == selected && selectionToolbarLayout.virtual == virtual && selectionToolbarLayout.recording == recording && selectionToolbarLayout.launcher == launcherVisible {
		return selectionToolbarLayout.bounds
	}
	var bounds PointRect
	if launcherVisible {
		bounds = PointRect{vsx + max(0, (vsw-360)/2), vsy + 24, 360, 54}
	} else {
		width, _ := toolbarLayout(recording)
		bounds = placeSelectionToolbar(selected, selectionToolbarWorkArea(selected), width, toolbarHeight)
	}
	selectionToolbarLayout.valid = true
	selectionToolbarLayout.selection, selectionToolbarLayout.virtual = selected, virtual
	selectionToolbarLayout.recording, selectionToolbarLayout.launcher = recording, launcherVisible
	selectionToolbarLayout.bounds = bounds
	return bounds
}

func renderToolbarSurface(surface *rpDIB, recording, launcher bool, width, height int) error {
	if surface.dc == 0 || surface.w != width || surface.h != height {
		surface.close()
		if err := surface.create(width, height); err != nil {
			surface.close()
			return err
		}
	}
	if launcher {
		fill(surface.dc, winRect{0, 0, int32(width), int32(height)}, rgb(25, 34, 49))
		textAt(surface.dc, 18, 19, "ClipRec · 框选录制", rgb(220, 238, 255))
		textAt(surface.dc, 289, 19, "关闭", rgb(220, 230, 240))
	} else {
		paintRecordingToolbar(surface.dc, recording)
	}
	rpG("GdiFlush")
	// GDI emits RGB with zero alpha. Publish an opaque interior and correctly
	// premultiplied antialiased rounded edges, so no white/empty intermediate
	// surface is ever handed to the compositor.
	pixels := surface.pixels()
	const radius = 8.0
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			dx := math.Max(radius-(float64(x)+.5), math.Max(float64(x)+.5-(float64(width)-radius), 0))
			dy := math.Max(radius-(float64(y)+.5), math.Max(float64(y)+.5-(float64(height)-radius), 0))
			alpha := byte(255)
			if dx > 0 && dy > 0 {
				coverage := math.Max(0, math.Min(1, radius+.5-math.Hypot(dx, dy)))
				alpha = byte(math.Round(255 * coverage))
			}
			i := (y*width + x) * 4
			for channel := 0; channel < 3; channel++ {
				pixels[i+channel] = byte((int(pixels[i+channel])*int(alpha) + 127) / 255)
			}
			pixels[i+3] = alpha
		}
	}
	return nil
}

func presentToolbar(recording bool) error {
	if err := ensureToolbarWindow(); err != nil {
		return err
	}
	bounds := selectionToolbarBounds(recording)
	visual := selectionToolbarVisual{recording: recording, launcher: launcherVisible}
	second := 0
	if recording {
		visual.starting, visual.stopping = captureStarting, captureStopping
		visual.paused, visual.busy = recordingCapturePaused(), recordingCaptureBusy()
		visual.placing, visual.annotation = toolbarState.placing, toolbarState.annotation
		second = int(recordingElapsed().Seconds())
	}
	full, clock, moved := toolbarRenderPlan(selectionToolbarCache, bounds, visual, second)
	if !full && !clock && !moved && selectionToolbarVisible {
		return nil
	}
	if full {
		if err := renderToolbarSurface(&selectionToolbarSurface, recording, launcherVisible, bounds.W, bounds.H); err != nil {
			return err
		}
	} else if clock {
		paintRecordingClock(selectionToolbarSurface.dc)
		rpG("GdiFlush")
		pixels := selectionToolbarSurface.pixels()
		for y := int(recordingToolbarClockRect.Top); y < int(recordingToolbarClockRect.Bottom); y++ {
			for x := int(recordingToolbarClockRect.Left); x < int(recordingToolbarClockRect.Right); x++ {
				pixels[(y*selectionToolbarSurface.w+x)*4+3] = 255
			}
		}
	}
	destination, source := winPoint{int32(bounds.X), int32(bounds.Y)}, winPoint{}
	size := winPoint{int32(bounds.W), int32(bounds.H)}
	blend := [4]byte{0, 0, 255, 1}
	var ok uintptr
	var publishErr error
	if moved || !selectionToolbarVisible {
		ok, _, publishErr = user32.NewProc("UpdateLayeredWindow").Call(barWnd, 0, uintptr(unsafe.Pointer(&destination)), uintptr(unsafe.Pointer(&size)), selectionToolbarSurface.dc, uintptr(unsafe.Pointer(&source)), 0, uintptr(unsafe.Pointer(&blend)), 2)
	} else {
		// A clock/style refresh replaces pixels only. Never move or resize an
		// already shown toolbar, even by resubmitting the same coordinates.
		ok, _, publishErr = user32.NewProc("UpdateLayeredWindow").Call(barWnd, 0, 0, 0, selectionToolbarSurface.dc, uintptr(unsafe.Pointer(&source)), 0, uintptr(unsafe.Pointer(&blend)), 2)
	}
	if ok == 0 {
		return fmt.Errorf("显示录制操作栏失败：%v", publishErr)
	}
	selectionToolbarCache = selectionToolbarPaintCache{true, bounds, visual, second}
	if full {
		// One line per state/tool change, never per timer tick. Correlate the
		// actual UI flags and submitted pixels with the running formal PID.
		phase := recordingSessionPhase(255)
		var part recordingSessionPart
		if captureSession != nil {
			view := captureSession.snapshot()
			phase, part = view.phase, view.active
		}
		digest := fnv.New64a()
		_, _ = digest.Write(selectionToolbarSurface.pixels())
		log.Printf("toolbar published pid=%d hwnd=%x session=%p part=%p phase=%d recording=%t starting=%t stopping=%t tools=%t placing=%t annotation=%d second=%d pixels=%x", os.Getpid(), barWnd, captureSession, part, phase, recording, visual.starting, visual.stopping, recordTools.active, visual.placing, visual.annotation, second, digest.Sum64())
	}
	if !selectionToolbarVisible {
		// All position/size/pixels were submitted above; showing cannot expose
		// a stale position or an unpainted frame and must never activate it.
		call(pShowWindow, barWnd, 4) // SW_SHOWNOACTIVATE
		selectionToolbarVisible = true
	}
	return nil
}
