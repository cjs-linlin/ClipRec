//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const WM_CLICK_FEEDBACK_DONE = WM_APP + 12
const clickCloseTimer = 4
const clickWindowStyles = WS_EX_LAYERED | WS_EX_TRANSPARENT | WS_EX_TOPMOST | WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE

var clickClassMu sync.Mutex
var clickClassReady bool
var clickWindowCallback = syscall.NewCallback(stickerWndProc)
var pClickFlush = gdi32.NewProc("GdiFlush")
var pClickUpdate = user32.NewProc("UpdateLayeredWindow")

// One lifetime-scoped request, released even after input-install/render failure.
// The injectable calls are also used by no-window ownership regressions.
type recordingTimerPeriod struct {
	active     bool
	begin, end func(uint32) uintptr
}

var recordingWinMM = syscall.NewLazyDLL("winmm.dll")

func (p *recordingTimerPeriod) start() {
	if p.active {
		return
	}
	if p.begin == nil {
		p.begin = func(ms uint32) uintptr {
			r, _, _ := recordingWinMM.NewProc("timeBeginPeriod").Call(uintptr(ms))
			return r
		}
	}
	if p.end == nil {
		p.end = func(ms uint32) uintptr {
			r, _, _ := recordingWinMM.NewProc("timeEndPeriod").Call(uintptr(ms))
			return r
		}
	}
	p.active = p.begin(1) == 0
}
func (p *recordingTimerPeriod) close() {
	if p.active {
		p.active = false
		p.end(1)
	}
}

type recordingCompositeSpan struct{ y, lo, hi int }

type nativeClickBackend struct {
	window           uintptr
	surface          rpDIB
	visible          bool
	restore          func()
	period           recordingTimerPeriod
	previous         []recordingCompositeSpan
	annotation       recordingAnnotationSnapshot
	annotationValid  bool
	annotationPixels []byte
	annotationSpans  []recordingCompositeSpan
	clickPixels      [clickSurfaceSize * clickSurfaceSize * 4]byte
	// Test-only injection publishes the exact owned-memory DIB without ever
	// allocating a desktop window. Production leaves this nil.
	submit func(PointRect, *rpDIB) error
}

func (b *nativeClickBackend) open() (uint32, int64, int64, error) {
	restore, _, err := nativeRecordingInputAPI().dpi()
	if err != nil {
		return 0, 0, 0, err
	}
	b.restore = restore
	clickClassMu.Lock()
	if !clickClassReady {
		cls := wndClass{CbSize: uint32(unsafe.Sizeof(wndClass{})), WndProc: clickWindowCallback, Instance: call(pGetModuleHandle, 0), ClassName: utf("ClipRecClickFeedbackV01")}
		if call(pRegisterClassEx, uintptr(unsafe.Pointer(&cls))) == 0 {
			err = errors.New("register feedback compositor class failed")
		} else {
			clickClassReady = true
		}
	}
	clickClassMu.Unlock()
	millis := uint32(call(user32.NewProc("GetDoubleClickTime")))
	width, height := int64(sysMetric(36)), int64(sysMetric(37))
	if err == nil && (millis < 1 || millis > 5000 || width < 1 || height < 1) {
		err = errors.New("system double click settings unavailable")
	}
	if err != nil {
		b.restore()
		b.restore = nil
		return millis, width, height, err
	}
	b.period.start()
	return millis, width, height, nil
}

func intersectRecordingVisual(a, c PointRect) PointRect {
	x, y := max(a.X, c.X), max(a.Y, c.Y)
	r, bottom := min(a.X+a.W, c.X+c.W), min(a.Y+a.H, c.Y+c.H)
	if a.W <= 0 || a.H <= 0 || c.W <= 0 || c.H <= 0 || r <= x || bottom <= y {
		return PointRect{}
	}
	return PointRect{x, y, r - x, bottom - y}
}
func unionRecordingVisual(a, c PointRect) PointRect {
	if a.W <= 0 || a.H <= 0 {
		return c
	}
	if c.W <= 0 || c.H <= 0 {
		return a
	}
	x, y := min(a.X, c.X), min(a.Y, c.Y)
	return PointRect{x, y, max(a.X+a.W, c.X+c.W) - x, max(a.Y+a.H, c.Y+c.H) - y}
}

// Capacity grows in small blocks rather than reallocating a desktop-sized DIB
// on every drag pixel. Damage spans clear only the pixels touched last frame,
// including when the publication's origin changes or a visual disappears.
func (b *nativeClickBackend) canvas(width, height int) error {
	if width <= 0 || height <= 0 || width > 32768 || height > 32768 || int64(width)*int64(height) > 64000000 {
		return errors.New("recording compositor dimensions invalid")
	}
	if b.surface.dc != 0 && b.surface.w >= width && b.surface.h >= height {
		return nil
	}
	w, h := max(b.surface.w, (width+127)&^127), max(b.surface.h, (height+127)&^127)
	if w > 32768 || h > 32768 || int64(w)*int64(h) > 64000000 {
		w, h = width, height
	}
	b.surface.close()
	if err := b.surface.create(w, h); err != nil {
		b.surface.close()
		return err
	}
	clear(b.surface.pixels())
	b.previous = b.previous[:0]
	return nil
}
func (b *nativeClickBackend) clearPrevious() {
	pixels := b.surface.pixels()
	for _, span := range b.previous {
		clear(pixels[(span.y*b.surface.w+span.lo)*4 : (span.y*b.surface.w+span.hi)*4])
	}
	b.previous = b.previous[:0]
}

func recordingAnnotationRasterSpans(spans []recordingCompositeSpan, s recordingAnnotationSnapshot) []recordingCompositeSpan {
	spans = spans[:0]
	w, h := s.Bounds.W, s.Bounds.H
	if s.Kind == annotationFrame {
		const reach = recordingFramePadding + 12
		for y := 0; y < h; y++ {
			if y < reach || y >= h-reach || w <= 2*reach {
				spans = append(spans, recordingCompositeSpan{y, 0, w})
			} else {
				spans = append(spans, recordingCompositeSpan{y, 0, reach}, recordingCompositeSpan{y, w - reach, w})
			}
		}
		return spans
	}
	a := recordingVectorPoint{float64(s.Arrow.X1 - s.Bounds.X), float64(s.Arrow.Y1 - s.Bounds.Y)}
	c := recordingVectorPoint{float64(s.Arrow.X2 - s.Bounds.X), float64(s.Arrow.Y2 - s.Bounds.Y)}
	dx, dy := c.x-a.x, c.y-a.y
	length := math.Hypot(dx, dy)
	if length < .001 {
		return spans
	}
	ux, uy := dx/length, dy/length
	head := math.Min(24, math.Max(12, length*.22))
	left := recordingVectorPoint{c.x - head*(ux*.866-uy*.5), c.y - head*(uy*.866+ux*.5)}
	right := recordingVectorPoint{c.x - head*(ux*.866+uy*.5), c.y - head*(uy*.866-ux*.5)}
	segments := [3][2]recordingVectorPoint{{a, c}, {left, c}, {right, c}}
	for y := 0; y < h; y++ {
		lo, hi := w, -1
		for _, segment := range segments {
			p, q := segment[0], segment[1]
			py := float64(y) + .5
			if py < math.Min(p.y, q.y)-14 || py > math.Max(p.y, q.y)+14 {
				continue
			}
			x0, x1 := p.x, q.x
			if math.Abs(q.y-p.y) > .001 {
				t0 := math.Max(0, math.Min(1, (py-14-p.y)/(q.y-p.y)))
				t1 := math.Max(0, math.Min(1, (py+14-p.y)/(q.y-p.y)))
				x0, x1 = p.x+t0*(q.x-p.x), p.x+t1*(q.x-p.x)
			}
			lo = min(lo, max(0, int(math.Floor(math.Min(x0, x1)-14))))
			hi = max(hi, min(w-1, int(math.Ceil(math.Max(x0, x1)+14))))
		}
		if hi >= lo {
			spans = append(spans, recordingCompositeSpan{y, lo, hi + 1})
		}
	}
	return spans
}

func (b *nativeClickBackend) blendSpan(bounds, sourceBounds PointRect, source []byte, span recordingCompositeSpan, alpha byte) {
	y := sourceBounds.Y + span.y - bounds.Y
	lo, hi := max(0, sourceBounds.X+span.lo-bounds.X), min(bounds.W, sourceBounds.X+span.hi-bounds.X)
	if y < 0 || y >= bounds.H || hi <= lo {
		return
	}
	pixels := b.surface.pixels()
	src := (span.y*sourceBounds.W + lo + bounds.X - sourceBounds.X) * 4
	dst := (y*b.surface.w + lo) * 4
	for x := lo; x < hi; x++ {
		a := (int(source[src+3])*int(alpha) + 127) / 255
		if a != 0 {
			for c := 0; c < 3; c++ {
				foreground := (int(source[src+c])*int(alpha) + 127) / 255
				pixels[dst+c] = byte(min(255, foreground+(int(pixels[dst+c])*(255-a)+127)/255))
			}
			pixels[dst+3] = byte(min(255, a+(int(pixels[dst+3])*(255-a)+127)/255))
		}
		src += 4
		dst += 4
	}
	b.previous = append(b.previous, recordingCompositeSpan{y, lo, hi})
}

func (b *nativeClickBackend) compose(policy recordingClickPolicy, pulses [clickPoolSize]recordingClickPulse, now time.Time) error {
	var bounds PointRect
	var annotation *recordingAnnotationSnapshot
	alpha := byte(255)
	if snapshot := recordingAnnotationState.Load(); snapshot != nil && snapshot.Visible && snapshot.Region == policy.Region {
		alive := true
		if !snapshot.Held {
			_, alpha, alive = recordingAnnotationVisual(now.Sub(snapshot.Born))
		}
		if alive {
			annotation = snapshot
			bounds = intersectRecordingVisual(snapshot.Bounds, policy.Region)
		}
	}
	for _, pulse := range pulses {
		if pulse.ID == 0 || now.Before(pulse.Born) || now.Sub(pulse.Born) >= clickSingleDuration {
			continue
		}
		r := PointRect{int(pulse.X) - clickSurfaceSize/2, int(pulse.Y) - clickSurfaceSize/2, clickSurfaceSize, clickSurfaceSize}
		bounds = unionRecordingVisual(bounds, intersectRecordingVisual(r, policy.Region))
	}
	if bounds.W <= 0 || bounds.H <= 0 {
		if b.visible {
			call(pShowWindow, b.window, SW_HIDE)
			b.visible = false
		}
		return nil
	}
	if err := b.canvas(bounds.W, bounds.H); err != nil {
		return err
	}
	b.clearPrevious()
	if annotation != nil {
		if !b.annotationValid || b.annotation.Bounds != annotation.Bounds || b.annotation.Kind != annotation.Kind || b.annotation.Arrow != annotation.Arrow {
			var err error
			if annotation.Kind == annotationFrame {
				b.annotationPixels = recordingFramePixelsInto(b.annotationPixels, annotation.Bounds.W, annotation.Bounds.H)
			} else {
				b.annotationPixels, err = draggedArrowPixelsInto(b.annotationPixels, annotation.Bounds, annotation.Arrow)
			}
			if err != nil {
				return err
			}
			if len(b.annotationPixels) == 0 {
				return errors.New("recording annotation raster unavailable")
			}
			b.annotation = *annotation
			b.annotationValid = true
			b.annotationSpans = recordingAnnotationRasterSpans(b.annotationSpans, *annotation)
		}
		for _, span := range b.annotationSpans {
			b.blendSpan(bounds, annotation.Bounds, b.annotationPixels, span, alpha)
		}
	}
	for _, pulse := range pulses {
		if !renderRecordingClick(pulse, policy.Region, now, b.clickPixels[:]) {
			continue
		}
		r := PointRect{int(pulse.X) - clickSurfaceSize/2, int(pulse.Y) - clickSurfaceSize/2, clickSurfaceSize, clickSurfaceSize}
		for y := 0; y < clickSurfaceSize; y++ {
			b.blendSpan(bounds, r, b.clickPixels[:], recordingCompositeSpan{y, 0, clickSurfaceSize}, 255)
		}
	}
	if b.submit != nil {
		return b.submit(bounds, &b.surface)
	}
	if b.window == 0 {
		b.window = createWnd("ClipRecClickFeedbackV01", clickWindowStyles, WS_POPUP, 0, 0, 1, 1, 0)
		if b.window == 0 {
			return errors.New("create unified recording visual window failed")
		}
	}
	call(pClickFlush)
	position, size, origin := winPoint{int32(bounds.X), int32(bounds.Y)}, winPoint{int32(bounds.W), int32(bounds.H)}, winPoint{}
	blend := [4]byte{0, 0, 255, 1}
	if call(pClickUpdate, b.window, 0, uintptr(unsafe.Pointer(&position)), uintptr(unsafe.Pointer(&size)), b.surface.dc, uintptr(unsafe.Pointer(&origin)), 0, uintptr(unsafe.Pointer(&blend)), 2) == 0 {
		return errors.New("publish unified recording visual frame failed")
	}
	if !b.visible {
		call(pShowWindow, b.window, 4)
		b.visible = true
		recordingPreviewStackEffect(b.window)
	}
	return nil
}
func (b *nativeClickBackend) pump() error {
	var msg winMSG
	for i := 0; i < 64 && call(user32.NewProc("PeekMessageW"), uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1) != 0; i++ {
		if msg.Message == 0x0012 {
			return errors.New("recording compositor received quit")
		}
		call(pTranslateMessage, uintptr(unsafe.Pointer(&msg)))
		call(pDispatchMessage, uintptr(unsafe.Pointer(&msg)))
	}
	return nil
}
func (b *nativeClickBackend) close() error {
	var result error
	if b.window != 0 {
		if call(pDestroyWindow, b.window) == 0 {
			result = errors.New("destroy unified recording visual window failed")
		}
		b.window = 0
	}
	b.visible = false
	b.surface.close()
	b.period.close()
	if b.restore != nil {
		b.restore()
		b.restore = nil
	}
	return result
}

// These coordinator fields belong exclusively to the existing UI thread.
var currentClickFeedback *recordingClickSession
var clickFeedbackGeneration uint64
var closingForClickFeedback bool

// Linked to "1" only in the desktop hand-test build.
var integratedManualBuild string

func configureRecordingManualBuild() error {
	if integratedManualBuild != "1" {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	root := filepath.Join(filepath.Dir(exe), "manual-data")
	temp := filepath.Join(root, "tmp")
	if err := os.MkdirAll(temp, 0755); err != nil {
		return err
	}
	for name, value := range map[string]string{
		"CLIPREC_MANUAL_ROOT": root, "CLIPREC_G2_TEST_PROFILE": root,
		"CLIPREC_EDITOR_TRACE_PATH": filepath.Join(root, "playback-diagnostics.json"), "TEMP": temp, "TMP": temp,
	} {
		if err := os.Setenv(name, value); err != nil {
			return err
		}
	}
	return nil
}

func currentClickPolicy(region PointRect) recordingClickPolicy {
	policy := recordingClickPolicy{Region: region}
	var rect winRect
	if barWnd != 0 && call(user32.NewProc("GetWindowRect"), barWnd, uintptr(unsafe.Pointer(&rect))) != 0 {
		policy.Toolbar = PointRect{int(rect.Left), int(rect.Top), int(rect.Right - rect.Left), int(rect.Bottom - rect.Top)}
	}
	return policy
}
func policyPointer(policy recordingClickPolicy) *recordingClickPolicy { return &policy }
func startRecordingClickFeedback(region PointRect) {
	// A paused part waits for done, not for its queued UI notification. Retire
	// that completed owner before binding the resumed part; an old generation's
	// late notification must never clear the new session.
	if !clickFeedbackIdle() {
		return
	}
	clickFeedbackGeneration++
	s := newRecordingClickSession(clickFeedbackGeneration, currentClickPolicy(region))
	s.startPreview = func(region PointRect, frame func(time.Time) recordingPreviewFrame, cancel func(), report func(error)) recordingPreviewOwner {
		return startRecordingPreview(region, frame, cancel, report)
	}
	s.zoom = captureZoom
	if s.zoom != nil && !s.zoom.bindSession(s) {
		return
	}
	target := hostWnd
	s.notify = func(id uint64) { call(pPostMessage, target, WM_CLICK_FEEDBACK_DONE, uintptr(id), 0) }
	root := os.Getenv("CLIPREC_MANUAL_ROOT")
	s.persist = func(result recordingClickResult) {
		log.Printf("click feedback: session=%d started=%v single=%d double=%d transitions=%d drops=%d error=%s",
			result.Session, result.Started, result.Metrics.Singles, result.Metrics.Doubles, result.Metrics.Transitions, result.QueueDropped, result.Error)
		if root == "" {
			return
		}
		data, err := json.MarshalIndent(result, "", "  ")
		if err == nil {
			file, e := os.CreateTemp(root, ".click-feedback-*.tmp")
			if e != nil {
				err = e
			} else {
				path := file.Name()
				defer os.Remove(path)
				_, e = file.Write(data)
				closeErr := file.Close()
				err = errors.Join(e, closeErr)
				if err == nil {
					err = os.Rename(path, filepath.Join(root, "last-click-feedback.json"))
				}
			}
		}
		if err != nil {
			log.Printf("click feedback report: %v", err)
		}
	}
	currentClickFeedback = s
	input := &nativeRecordingInput{api: nativeRecordingInputAPI(), mouseOnly: false, gate: &s.gate,
		policy: func() recordingClickPolicy { return *s.policy.Load() }}
	go s.run(&nativeClickBackend{}, input)
}
func stopRecordingClickFeedback() {
	if currentClickFeedback != nil {
		currentClickFeedback.requestStop()
	}
}
func clickFeedbackIdle() bool {
	if currentClickFeedback == nil {
		return true
	}
	if !currentClickFeedback.finished() {
		return false
	}
	currentClickFeedback = nil
	return true
}
func finishRecordingClickFeedback(id uint64) {
	s := currentClickFeedback
	if s == nil || s.id != id || !s.finished() {
		return
	}
	currentClickFeedback = nil
	if closingForClickFeedback {
		if recordingZoomPending() {
			return
		}
		call(pKillTimer, hostWnd, clickCloseTimer)
		call(pDestroyWindow, hostWnd)
	} else if s.result.Error != "" {
		msgbox("点击反馈已停止，录制可继续。详细原因见录制日志。")
	}
}

// Construct the isolated App before newApp can touch default user folders.
func newRecordingDesktopApp() (*App, error) {
	root := os.Getenv("CLIPREC_MANUAL_ROOT")
	if root == "" {
		return newApp()
	}
	if !filepath.IsAbs(root) {
		return nil, fmt.Errorf("manual profile must be an absolute path")
	}
	return newRecordingManualApp(root)
}
func newRecordingManualApp(root string) (*App, error) {
	recordings, exports := filepath.Join(root, "Recordings"), filepath.Join(root, "exports")
	for _, path := range []string{recordings, exports} {
		if err := os.MkdirAll(path, 0755); err != nil {
			return nil, err
		}
	}
	return &App{ffmpeg: findProgram("ffmpeg"), ffprobe: findProgram("ffprobe"), recordings: recordings, exports: exports}, nil
}
