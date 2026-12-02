//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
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

type nativeClickSurface struct {
	hwnd, dc, bitmap, oldBitmap, bits uintptr
	visible                           bool
}

func (s *nativeClickSurface) close() error {
	var result error
	if s.hwnd != 0 {
		if call(pDestroyWindow, s.hwnd) == 0 {
			result = errors.New("destroy click window failed")
		}
		s.hwnd = 0
	}
	if s.oldBitmap != 0 {
		call(pSelectObject, s.dc, s.oldBitmap)
		s.oldBitmap = 0
	}
	if s.bitmap != 0 {
		if call(pDeleteObject, s.bitmap) == 0 {
			result = errors.Join(result, errors.New("delete click bitmap failed"))
		}
		s.bitmap = 0
	}
	if s.dc != 0 {
		if call(gdi32.NewProc("DeleteDC"), s.dc) == 0 {
			result = errors.Join(result, errors.New("delete click DC failed"))
		}
		s.dc = 0
	}
	s.bits = 0
	s.visible = false
	return result
}
func (s *nativeClickSurface) create() (err error) {
	defer func() {
		if err != nil {
			err = errors.Join(err, s.close())
		}
	}()
	s.hwnd = createWnd("ClipRecClickFeedbackV01", clickWindowStyles, WS_POPUP, 0, 0, clickSurfaceSize, clickSurfaceSize, 0)
	if s.hwnd == 0 {
		return errors.New("create click feedback window failed")
	}
	s.dc = call(gdi32.NewProc("CreateCompatibleDC"), 0)
	if s.dc == 0 {
		return errors.New("create click feedback DC failed")
	}
	header := bitmapInfoHeader{Size: 40, Width: clickSurfaceSize, Height: -clickSurfaceSize, Planes: 1, BitCount: 32}
	s.bitmap = call(gdi32.NewProc("CreateDIBSection"), s.dc, uintptr(unsafe.Pointer(&header)), 0, uintptr(unsafe.Pointer(&s.bits)), 0, 0)
	if s.bitmap == 0 || s.bits == 0 {
		return errors.New("create click feedback DIB failed")
	}
	s.oldBitmap = call(pSelectObject, s.dc, s.bitmap)
	if s.oldBitmap == 0 || s.oldBitmap == ^uintptr(0) {
		s.oldBitmap = 0
		return errors.New("select click feedback DIB failed")
	}
	return nil
}

type nativeClickBackend struct {
	surfaces [clickPoolSize]nativeClickSurface
	restore  func()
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
			err = errors.New("register click feedback window class failed")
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
	}
	return millis, width, height, err
}
func (b *nativeClickBackend) paint(slot int, pulse recordingClickPulse, pixels []byte) error {
	if slot < 0 || slot >= len(b.surfaces) || len(pixels) != clickSurfaceSize*clickSurfaceSize*4 {
		return errors.New("invalid click surface buffer")
	}
	s := &b.surfaces[slot]
	if s.hwnd == 0 {
		if err := s.create(); err != nil {
			return err
		}
	}
	// Same owner thread. Flush prior GDI work before rewriting native bits.
	call(pClickFlush)
	copy(unsafe.Slice((*byte)(unsafe.Pointer(s.bits)), len(pixels)), pixels)
	position := winPoint{pulse.X - clickSurfaceSize/2, pulse.Y - clickSurfaceSize/2}
	size, source := winPoint{clickSurfaceSize, clickSurfaceSize}, winPoint{}
	blend := [4]byte{0, 0, 255, 1}
	if call(pClickUpdate, s.hwnd, 0, uintptr(unsafe.Pointer(&position)), uintptr(unsafe.Pointer(&size)), s.dc,
		uintptr(unsafe.Pointer(&source)), 0, uintptr(unsafe.Pointer(&blend)), 2) == 0 {
		return errors.New("update click feedback window failed")
	}
	if !s.visible {
		call(pSetWindowPos, s.hwnd, HWND_TOPMOST, uintptr(position.X), uintptr(position.Y), clickSurfaceSize, clickSurfaceSize, 0x10|0x40)
		s.visible = true
	}
	recordingPreviewStackEffect(s.hwnd)
	return nil
}
func (b *nativeClickBackend) hide(slot int) {
	s := &b.surfaces[slot]
	if s.visible {
		call(pShowWindow, s.hwnd, SW_HIDE)
		s.visible = false
	}
}
func (b *nativeClickBackend) pump() error {
	var msg winMSG
	for i := 0; i < 64 && call(user32.NewProc("PeekMessageW"), uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1) != 0; i++ {
		if msg.Message == 0x0012 {
			return errors.New("click renderer received quit")
		}
		call(pTranslateMessage, uintptr(unsafe.Pointer(&msg)))
		call(pDispatchMessage, uintptr(unsafe.Pointer(&msg)))
	}
	return nil
}
func (b *nativeClickBackend) close() error {
	var result error
	for i := range b.surfaces {
		result = errors.Join(result, b.surfaces[i].close())
	}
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
