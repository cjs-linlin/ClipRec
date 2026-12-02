//go:build windows

package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var rpMagDLL = syscall.NewLazyDLL("Magnification.dll")

// Pointer conversions must occur directly in these keep-alive call arguments.
//
//go:uintptrescapes
func rpU(n string, a ...uintptr) uintptr { r, _, _ := user32.NewProc(n).Call(a...); return r }

//go:uintptrescapes
func rpG(n string, a ...uintptr) uintptr { r, _, _ := gdi32.NewProc(n).Call(a...); return r }

//go:uintptrescapes
func rpK(n string, a ...uintptr) uintptr { r, _, _ := kernel32.NewProc(n).Call(a...); return r }

//go:uintptrescapes
func rpM(n string, a ...uintptr) uintptr { r, _, _ := rpMagDLL.NewProc(n).Call(a...); return r }
func rpSigned(x int) uintptr             { return uintptr(int64(x)) }
func rpWide(s string) *uint16            { p, _ := syscall.UTF16PtrFromString(s); return p }
func rpTick() int64                      { return int64(rpK("GetTickCount64")) }
func init() {
	recordingPreviewNativeFactory = func() recordingPreviewBackend { return &recordingPreviewWindows{} }
}

type rpPoint struct{ X, Y int32 }
type rpRect struct{ L, T, R, B int32 }
type rpCursorInfo struct {
	Size, Flags uint32
	Cursor      uintptr
	Point       rpPoint
}
type rpIconInfo struct {
	Icon        int32
	HotX, HotY  uint32
	Mask, Color uintptr
}
type rpBitmap struct {
	Type, Width, Height, Stride int32
	Planes, Bits                uint16
	Data                        uintptr
}
type rpHeader struct {
	Size                    uint32
	Width, Height           int32
	Planes, Bits            uint16
	Compression, ImageBytes uint32
	XPels, YPels            int32
	Colors, Important       uint32
}
type rpDIB struct {
	dc, bitmap, old, bits uintptr
	w, h                  int
}

func (d *rpDIB) create(w, h int) error {
	d.w, d.h = w, h
	d.dc = rpG("CreateCompatibleDC", 0)
	if d.dc == 0 {
		return errors.New("R18: create memory DC failed")
	}
	header := rpHeader{Size: 40, Width: int32(w), Height: -int32(h), Planes: 1, Bits: 32}
	d.bitmap = rpG("CreateDIBSection", d.dc, uintptr(unsafe.Pointer(&header)), 0, uintptr(unsafe.Pointer(&d.bits)), 0, 0)
	if d.bitmap == 0 || d.bits == 0 {
		return errors.New("R18: create preview bitmap failed")
	}
	d.old = rpG("SelectObject", d.dc, d.bitmap)
	if d.old == 0 || d.old == ^uintptr(0) {
		d.old = 0
		return errors.New("R18: select preview bitmap failed")
	}
	return nil
}
func (d *rpDIB) close() {
	if d.old != 0 {
		rpG("SelectObject", d.dc, d.old)
	}
	if d.bitmap != 0 {
		rpG("DeleteObject", d.bitmap)
	}
	if d.dc != 0 {
		rpG("DeleteDC", d.dc)
	}
	*d = rpDIB{}
}
func (d *rpDIB) pixels() []byte { return unsafe.Slice((*byte)(unsafe.Pointer(d.bits)), d.w*d.h*4) }

// All fields are fixed numeric values; no Go-owned pointers cross processes.
type rpShared struct {
	Ready, Armed, Epoch, Ack, Cancel, Failed, NoFutureHide uint64
	Lease, Heartbeat                                       int64
}
type rpMapping struct {
	handle, base uintptr
	state        *rpShared
}

func rpMap(h uintptr) (rpMapping, error) {
	b := rpK("MapViewOfFile", h, 0xf001f, 0, 0, unsafe.Sizeof(rpShared{}))
	if b == 0 {
		return rpMapping{}, errors.New("R18: map guardian state failed")
	}
	return rpMapping{h, b, (*rpShared)(unsafe.Pointer(b))}, nil
}
func (m *rpMapping) close() {
	if m.base != 0 {
		rpK("UnmapViewOfFile", m.base)
	}
	if m.handle != 0 {
		rpK("CloseHandle", m.handle)
	}
	*m = rpMapping{}
}
func rpCursorQuery() (rpCursorInfo, error) {
	c := rpCursorInfo{Size: uint32(unsafe.Sizeof(rpCursorInfo{}))}
	if rpU("GetCursorInfo", uintptr(unsafe.Pointer(&c))) == 0 {
		return c, errors.New("R18: query system cursor failed")
	}
	return c, nil
}
func rpRestoreCursor(logger func(string) error) (bool, error) {
	ok := rpM("MagShowSystemCursor", 1) != 0
	c, e := rpCursorQuery()
	verified := recordingPreviewRestoreVerified(ok, e == nil, c.Flags, c.Cursor)
	le := logger(fmt.Sprintf("R18 restore: api=%t query=%v flags=%d cursor=%x verified=%t", ok, e, c.Flags, c.Cursor, verified))
	return verified, le
}

type recordingPreviewWindows struct {
	region                  PointRect
	window, screen, dpiOld  uintptr
	raw, out                rpDIB
	m                       rpMapping
	guardDone               chan struct{}
	guardLog                *os.File
	hidden, opened, closing bool
	shown                   bool
	stackedToolbar          PointRect
	claimed                 bool
	virtual                 [4]int
}

var rpVisibleWindow atomic.Uintptr
var rpOwner atomic.Bool
var rpClassOnce sync.Once
var rpClassErr error

func rpWindowProc(hwnd uintptr, message uint32, w, l uintptr) uintptr {
	if message == 0x84 {
		return ^uintptr(0)
	}
	if message == 0x21 {
		return 3
	}
	return rpU("DefWindowProcW", hwnd, uintptr(message), w, l)
}

func (b *recordingPreviewWindows) open(region PointRect) error {
	if !rpOwner.CompareAndSwap(false, true) {
		return errors.New("R18: previous preview/recovery is still active")
	}
	b.claimed = true
	b.region = region
	b.dpiOld = rpU("SetThreadDpiAwarenessContext", ^uintptr(3))
	if b.dpiOld == 0 {
		return errors.New("R18: physical-pixel DPI context unavailable")
	}
	if rpU("AreDpiAwarenessContextsEqual", rpU("GetThreadDpiAwarenessContext"), ^uintptr(3)) == 0 {
		return errors.New("R18: physical-pixel DPI context unverified")
	}
	for i := range b.virtual {
		b.virtual[i] = int(int32(rpU("GetSystemMetrics", uintptr(76+i))))
	}
	if err := b.raw.create(region.W, region.H); err != nil {
		return err
	}
	if err := b.out.create(region.W, region.H); err != nil {
		return err
	}
	b.screen = rpU("GetDC", 0)
	if b.screen == 0 {
		return errors.New("R18: desktop capture DC unavailable")
	}
	if rpM("MagInitialize") == 0 {
		return errors.New("R18: magnification cursor API unavailable")
	}
	b.opened = true
	if err := b.startGuard(); err != nil {
		return err
	}
	rpClassOnce.Do(func() {
		name := rpWide("ClipRecRecordingPreviewV1")
		cls := wndClass{CbSize: uint32(unsafe.Sizeof(wndClass{})), WndProc: syscall.NewCallback(rpWindowProc), Instance: rpK("GetModuleHandleW", 0), ClassName: name}
		if rpU("RegisterClassExW", uintptr(unsafe.Pointer(&cls))) == 0 {
			rpClassErr = errors.New("R18: register preview window failed")
		}
	})
	if rpClassErr != nil {
		return rpClassErr
	}
	b.window = rpU("CreateWindowExW", 0x080800a8, uintptr(unsafe.Pointer(rpWide("ClipRecRecordingPreviewV1"))), uintptr(unsafe.Pointer(rpWide(""))), 0x80000000, rpSigned(region.X), rpSigned(region.Y), uintptr(region.W), uintptr(region.H), 0, 0, rpK("GetModuleHandleW", 0), 0)
	if b.window == 0 {
		return errors.New("R18: create transparent preview failed")
	}
	var affinity uint32
	if rpU("SetWindowDisplayAffinity", b.window, 0x11) == 0 || rpU("GetWindowDisplayAffinity", b.window, uintptr(unsafe.Pointer(&affinity))) == 0 || affinity != 0x11 {
		return errors.New("R18: capture exclusion unavailable; preview remains hidden")
	}
	return nil
}
func (b *recordingPreviewWindows) startGuard() error {
	h := rpK("CreateFileMappingW", ^uintptr(0), 0, 4, 0, unsafe.Sizeof(rpShared{}), 0)
	if h == 0 {
		return errors.New("R18: create guardian mapping failed")
	}
	var err error
	b.m, err = rpMap(h)
	if err != nil {
		rpK("CloseHandle", h)
		return err
	}
	ready := rpK("CreateEventW", 0, 1, 0, 0)
	parent := rpK("OpenProcess", 0x00100000, 1, uintptr(os.Getpid()))
	if ready != 0 {
		defer rpK("CloseHandle", ready)
	}
	if parent != 0 {
		defer rpK("CloseHandle", parent)
	}
	if ready == 0 || parent == 0 {
		return errors.New("R18: create real guardian wait handles failed")
	}
	root := os.Getenv("CLIPREC_MANUAL_ROOT")
	if root == "" {
		root, err = os.UserCacheDir()
		if err != nil {
			return err
		}
		root = filepath.Join(root, "ClipRec")
	}
	if !filepath.IsAbs(root) {
		return errors.New("R18: guardian log directory is not absolute")
	}
	if err = os.MkdirAll(root, 0755); err != nil {
		return err
	}
	b.guardLog, err = os.OpenFile(filepath.Join(root, "recording-preview-guard.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	logHandle := b.guardLog.Fd()
	for _, handle := range []uintptr{h, ready, logHandle} {
		if rpK("SetHandleInformation", handle, 1, 1) == 0 {
			return errors.New("R18: make guardian handle inheritable failed")
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	args := []string{"--recording-preview-guard"}
	for _, handle := range []uintptr{h, parent, ready, logHandle} {
		args = append(args, strconv.FormatUint(uint64(handle), 10))
	}
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, AdditionalInheritedHandles: []syscall.Handle{syscall.Handle(h), syscall.Handle(parent), syscall.Handle(ready), syscall.Handle(logHandle)}}
	hideCommandWindow(cmd)
	if err = cmd.Start(); err != nil {
		return fmt.Errorf("R18: start cursor recovery guardian: %w", err)
	}
	b.guardDone = make(chan struct{})
	go func() { _ = cmd.Wait(); close(b.guardDone) }()
	until := rpTick() + 2500
	for rpK("WaitForSingleObject", ready, 20) != 0 {
		select {
		case <-b.guardDone:
			return errors.New("R18: recovery guardian exited before ready")
		default:
		}
		if rpTick() > until {
			return errors.New("R18: recovery guardian ready timeout")
		}
	}
	if atomic.LoadUint64(&b.m.state.Ready) != 1 {
		return errors.New("R18: guardian state not ready")
	}
	return nil
}
func (b *recordingPreviewWindows) guardAlive() bool {
	if b.guardDone == nil {
		return false
	}
	select {
	case <-b.guardDone:
		return false
	default:
		return atomic.LoadUint64(&b.m.state.Ready) == 1 && atomic.LoadUint64(&b.m.state.Failed) == 0 && rpTick()-atomic.LoadInt64(&b.m.state.Heartbeat) <= 300
	}
}
func (b *recordingPreviewWindows) hideSystem() error {
	if b.hidden {
		return nil
	}
	s := b.m.state
	if b.closing || !b.guardAlive() || atomic.LoadUint64(&s.Cancel) != 0 || atomic.LoadUint64(&s.NoFutureHide) != 0 {
		return errors.New("R18: cursor recovery guardian unavailable")
	}
	c, e := rpCursorQuery()
	if e != nil || c.Flags != 1 {
		return errors.New("R18: source cursor is not available for draw_mouse=1")
	}
	if e = log.Output(2, fmt.Sprintf("R18 before-hide: flags=%d cursor=%x", c.Flags, c.Cursor)); e != nil {
		return e
	}
	epoch := atomic.AddUint64(&s.Epoch, 1)
	atomic.StoreInt64(&s.Lease, rpTick()+1500)
	atomic.StoreUint64(&s.Armed, 1)
	until := rpTick() + 250
	for atomic.LoadUint64(&s.Ack) != epoch {
		if !b.guardAlive() || rpTick() > until {
			return errors.New("R18: guardian did not acknowledge cursor recovery arm")
		}
		time.Sleep(time.Millisecond)
	}
	if atomic.LoadUint64(&s.Failed) != 0 || atomic.LoadUint64(&s.Cancel) != 0 || atomic.LoadUint64(&s.Armed) != 1 || rpTick() >= atomic.LoadInt64(&s.Lease) {
		return errors.New("R18: cursor arm canceled before hide")
	}
	b.hidden = true
	ok := rpM("MagShowSystemCursor", 0) != 0
	c, e = rpCursorQuery()
	le := log.Output(2, fmt.Sprintf("R18 after-hide: api=%t query=%v flags=%d cursor=%x", ok, e, c.Flags, c.Cursor))
	if !recordingPreviewRestoreVerified(ok, e == nil, c.Flags, c.Cursor) || le != nil || atomic.LoadUint64(&s.Failed) != 0 || atomic.LoadUint64(&s.Cancel) != 0 {
		return errors.New("R18: hiding invalidated source cursor; preview disabled")
	}
	if c.Flags != 1 || c.Cursor == 0 {
		return errors.New("R18: hiding made source cursor unavailable; original draw_mouse unchanged")
	}
	return nil
}
func (b *recordingPreviewWindows) hide() error {
	presentedRecordingView.Store(nil)
	if b.window != 0 && b.shown {
		rpU("ShowWindow", b.window, 0)
		rpVisibleWindow.CompareAndSwap(b.window, 0)
		b.shown = false
	}
	return b.restoreSystem()
}
func (b *recordingPreviewWindows) restoreSystem() error {
	if b.m.state == nil || (!b.hidden && atomic.LoadUint64(&b.m.state.Armed) == 0) {
		return nil
	}
	restored, logErr := rpRestoreCursor(func(s string) error { return log.Output(2, s) })
	if logErr != nil {
		atomic.OrUint64(&b.m.state.Failed, 2)
	}
	if !restored {
		atomic.OrUint64(&b.m.state.Failed, 1)
		return errors.Join(errors.New("R18: cursor restoration unverified; guardian remains armed"), logErr)
	}
	b.hidden = false
	atomic.StoreUint64(&b.m.state.Armed, 0)
	return logErr
}
func (b *recordingPreviewWindows) close() error {
	if !b.claimed {
		return nil
	}
	b.closing = true // Same owner thread: every admitted hide FFI has returned.
	err := b.hide()
	if b.m.state != nil {
		// This is an entry-closure promise, not a successful-restore claim.
		// The guardian still requires its own verified restoration to disarm.
		atomic.StoreUint64(&b.m.state.NoFutureHide, 1)
		atomic.StoreUint64(&b.m.state.Cancel, 1)
	}
	if b.guardDone != nil {
		select {
		case <-b.guardDone:
		case <-time.After(2 * time.Second):
			err = errors.Join(err, errors.New("R18: guardian is still retrying restoration"))
		}
	}
	if b.m.state != nil && atomic.LoadUint64(&b.m.state.Failed)&2 != 0 {
		err = errors.Join(err, errors.New("R18: cursor restoration log failed"))
	}
	if b.window != 0 {
		rpU("DestroyWindow", b.window)
	}
	if b.screen != 0 {
		rpU("ReleaseDC", 0, b.screen)
	}
	b.raw.close()
	b.out.close()
	b.m.close()
	if b.guardLog != nil {
		err = errors.Join(err, b.guardLog.Close())
	}
	if b.opened {
		rpM("MagUninitialize")
	}
	if b.dpiOld != 0 {
		rpU("SetThreadDpiAwarenessContext", b.dpiOld)
	}
	if b.guardDone == nil {
		rpOwner.Store(false)
	} else {
		done := b.guardDone
		select {
		case <-done:
			rpOwner.Store(false)
		default:
			go func() { <-done; rpOwner.Store(false) }()
		}
	}
	return err
}

type rpCursorImage struct {
	handle                    uintptr
	point                     rpPoint
	hotX, hotY, width, height int
	present                   bool
}

func rpReadCursor() (image rpCursorImage, err error) {
	c, e := rpCursorQuery()
	if e != nil {
		return image, errors.New("R18: actual source cursor is unavailable")
	}
	image.point = c.Point
	if c.Flags != 1 {
		return image, nil
	}
	if c.Cursor == 0 {
		return image, errors.New("R18: showing cursor has no resource")
	}
	image.present = true
	image.handle = rpU("CopyIcon", c.Cursor)
	if image.handle == 0 {
		return image, errors.New("R18: copy actual cursor failed")
	}
	defer func() {
		if err != nil {
			rpU("DestroyCursor", image.handle)
		}
	}()
	var info rpIconInfo
	if rpU("GetIconInfo", image.handle, uintptr(unsafe.Pointer(&info))) == 0 {
		return image, errors.New("R18: actual cursor hotspot unavailable")
	}
	if info.Mask != 0 {
		defer rpG("DeleteObject", info.Mask)
	}
	if info.Color != 0 {
		defer rpG("DeleteObject", info.Color)
	}
	bitmap := info.Color
	if bitmap == 0 {
		bitmap = info.Mask
	}
	var size rpBitmap
	if bitmap == 0 || rpG("GetObjectW", bitmap, unsafe.Sizeof(size), uintptr(unsafe.Pointer(&size))) != unsafe.Sizeof(size) {
		return image, errors.New("R18: actual cursor bitmap unavailable")
	}
	image.width, image.height = int(size.Width), int(size.Height)
	if info.Color == 0 {
		image.height /= 2
	}
	image.hotX, image.hotY = int(info.HotX), int(info.HotY)
	image.point = c.Point
	w, h := int(rpU("GetSystemMetrics", 11)), int(rpU("GetSystemMetrics", 12))
	if !recordingCursorGeometryAligned(image.width, image.height, image.hotX, image.hotY, w, h) {
		return image, fmt.Errorf("R18 alignment blocked: actual cursor intrinsic=%dx%d default DrawIcon=%dx%d hotspot=(%d,%d); original draw_mouse unchanged", image.width, image.height, w, h, image.hotX, image.hotY)
	}
	return image, nil
}

func recordingCursorGeometryAligned(width, height, hotX, hotY, defaultW, defaultH int) bool {
	return width == defaultW && height == defaultH && width > 0 && height > 0 && hotX >= 0 && hotY >= 0 && hotX < width && hotY < height
}
func (b *recordingPreviewWindows) step(f recordingPreviewFrame) (bool, error) {
	if !b.guardAlive() {
		return false, errors.New("R18: cursor recovery guardian failed")
	}
	for i, v := range b.virtual {
		if int(int32(rpU("GetSystemMetrics", uintptr(76+i)))) != v {
			return true, nil
		}
	}
	// Only geometry/visibility is needed before capture. CopyIcon/GetIconInfo
	// stays after capture, exactly once per frame, with the actual hotspot.
	before, e := rpCursorQuery()
	if e != nil {
		return false, e
	}
	boundary := recordingPreviewBoundary(b.region, f.Toolbar, f.View, before.Point.X, before.Point.Y)
	toolbarHit := recordingPreviewToolbarHit(b.region, f.Toolbar, f.View, before.Point.X, before.Point.Y)
	if toolbarHit {
		return false, b.hide()
	}
	if boundary {
		// Cursor travel through the gap to the toolbar (or a clipped visible
		// cursor at an edge) temporarily restores the native view. Keep the
		// physical F2 owner and its fixed anchor so returning can draw at once.
		return false, b.hide()
	}
	if before.Flags == 1 {
		e = b.hideSystem()
	} else {
		e = b.restoreSystem()
	}
	if e != nil {
		return false, e
	}
	atomic.StoreInt64(&b.m.state.Lease, rpTick()+1500)
	if rpG("BitBlt", b.raw.dc, 0, 0, uintptr(b.region.W), uintptr(b.region.H), b.screen, rpSigned(b.region.X), rpSigned(b.region.Y), 0x00cc0020|0x40000000) == 0 {
		return false, errors.New("R18: physical desktop capture failed")
	}
	c, e := rpReadCursor()
	if e != nil {
		return false, e
	}
	if c.handle != 0 {
		defer func() { rpG("GdiFlush"); rpU("DestroyCursor", c.handle) }()
	}
	if recordingPreviewToolbarHit(b.region, f.Toolbar, f.View, c.point.X, c.point.Y) {
		return false, b.hide()
	}
	if recordingPreviewBoundary(b.region, f.Toolbar, f.View, c.point.X, c.point.Y) {
		return false, b.hide()
	}
	x, y := int(c.point.X)-b.region.X-c.hotX, int(c.point.Y)-b.region.Y-c.hotY
	if c.present {
		if e = b.hideSystem(); e != nil {
			return false, e
		}
		if b.hidden && rpU("DrawIconEx", b.raw.dc, rpSigned(x), rpSigned(y), c.handle, uintptr(c.width), uintptr(c.height), 0, 0, 3) == 0 {
			return false, errors.New("R18: draw actual cursor failed")
		}
	} else if e = b.restoreSystem(); e != nil {
		return false, e
	}
	v := f.View
	rpG("SetStretchBltMode", b.out.dc, 3)
	if rpG("StretchBlt", b.out.dc, rpSigned(-v.X), rpSigned(-v.Y), uintptr(v.Width), uintptr(v.Height), b.raw.dc, 0, 0, uintptr(b.region.W), uintptr(b.region.H), 0x00cc0020) == 0 || rpG("GdiFlush") == 0 {
		return false, errors.New("R18: scale source viewport failed")
	}
	dst, src, size := rpPoint{int32(b.region.X), int32(b.region.Y)}, rpPoint{}, rpPoint{int32(b.region.W), int32(b.region.H)}
	var updated uintptr
	if b.shown {
		updated = rpU("UpdateLayeredWindow", b.window, 0, 0, 0, b.out.dc, uintptr(unsafe.Pointer(&src)), 0, 0, 4)
	} else {
		updated = rpU("UpdateLayeredWindow", b.window, 0, uintptr(unsafe.Pointer(&dst)), uintptr(unsafe.Pointer(&size)), b.out.dc, uintptr(unsafe.Pointer(&src)), 0, 0, 4)
	}
	if updated == 0 {
		return false, errors.New("R18: present preview failed")
	}
	newlyShown := !b.shown
	if newlyShown {
		if rpU("SetWindowPos", b.window, ^uintptr(0), 0, 0, 0, 0, 0x0001|0x0002|0x0010|0x0040) == 0 {
			return false, errors.New("R18: show preview without activation failed")
		}
		b.shown = true
		rpVisibleWindow.Store(b.window)
	}
	presentedRecordingView.Store(&recordingViewTransform{b.region, f.View})
	if newlyShown || b.stackedToolbar != f.Toolbar {
		rpKeepToolbarAbove(f.Toolbar, b.window)
		b.stackedToolbar = f.Toolbar
	}
	var message winMSG
	for i := 0; i < 32 && rpU("PeekMessageW", uintptr(unsafe.Pointer(&message)), b.window, 0, 0, 1) != 0; i++ {
		if message.Message == 0x12 {
			return true, nil
		}
		rpU("TranslateMessage", uintptr(unsafe.Pointer(&message)))
		rpU("DispatchMessageW", uintptr(unsafe.Pointer(&message)))
	}
	return false, nil
}

// G1 calls this after showing one of its own surfaces. It is not an input
// transformation and never handles a foreign window.
func recordingPreviewStackEffect(hwnd uintptr) {
	preview := rpVisibleWindow.Load()
	if preview == 0 || hwnd == 0 || hwnd == preview {
		return
	}
	var pid uint32
	rpU("GetWindowThreadProcessId", hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid != uint32(os.Getpid()) {
		return
	}
	class := rpWindowClass(hwnd)
	if class != "ClipRecStickerV01" && class != "ClipRecClickFeedbackV01" {
		return
	}
	rpU("SetWindowPos", hwnd, preview, 0, 0, 0, 0, 0x0001|0x0002|0x0010)
}
func rpWindowClass(hwnd uintptr) string {
	var text [80]uint16
	if rpU("GetClassNameW", hwnd, uintptr(unsafe.Pointer(&text[0])), uintptr(len(text))) == 0 {
		return ""
	}
	return syscall.UTF16ToString(text[:])
}

type rpToolbarSearch struct {
	rect    PointRect
	preview uintptr
}

var rpToolbarCallback = syscall.NewCallback(func(hwnd, context uintptr) uintptr {
	s := (*rpToolbarSearch)(unsafe.Pointer(context))
	if hwnd == s.preview {
		return 1
	}
	var pid uint32
	rpU("GetWindowThreadProcessId", hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid != uint32(os.Getpid()) {
		return 1
	}
	if rpWindowClass(hwnd) != "ClipRecOverlayV02" {
		return 1
	}
	var r rpRect
	if rpU("GetWindowRect", hwnd, uintptr(unsafe.Pointer(&r))) == 0 {
		return 1
	}
	if int(r.L) == s.rect.X && int(r.T) == s.rect.Y && int(r.R-r.L) == s.rect.W && int(r.B-r.T) == s.rect.H {
		rpU("SetWindowPos", hwnd, ^uintptr(0), 0, 0, 0, 0, 0x0001|0x0002|0x0010)
	}
	return 1
})

func rpKeepToolbarAbove(r PointRect, preview uintptr) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	s := rpToolbarSearch{r, preview}
	rpU("EnumWindows", rpToolbarCallback, uintptr(unsafe.Pointer(&s)))
}

// Called only by main's early private guard branch, before normal app startup.
func runRecordingPreviewGuard(args []string) {
	if err := rpRunGuard(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
}
func rpRunGuard(args []string) error {
	if len(args) != 4 {
		return errors.New("invalid recording preview guardian handles")
	}
	handles := [4]uintptr{}
	for i, a := range args {
		n, e := strconv.ParseUint(a, 10, 64)
		if e != nil || n == 0 {
			return errors.New("invalid recording preview guardian handle")
		}
		handles[i] = uintptr(n)
	}
	m, e := rpMap(handles[0])
	if e != nil {
		return e
	}
	defer m.close()
	s := m.state
	defer rpK("CloseHandle", handles[1])
	defer rpK("CloseHandle", handles[2])
	f := os.NewFile(handles[3], "recording-preview-guard")
	defer f.Close()
	logger := log.New(f, "", log.LstdFlags)
	write := func(message string) error { return logger.Output(2, message) }
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if rpM("MagInitialize") == 0 {
		atomic.StoreUint64(&s.Failed, 1)
		return errors.New("recording preview guardian MagInitialize failed")
	}
	defer rpM("MagUninitialize")
	if e = write("R18 guardian ready: inherited real parent wait handle, numeric arm/epoch/lease"); e != nil {
		atomic.StoreUint64(&s.Failed, 1)
		return e
	}
	atomic.StoreInt64(&s.Heartbeat, rpTick())
	atomic.StoreUint64(&s.Ready, 1)
	if rpK("SetEvent", handles[2]) == 0 {
		atomic.StoreUint64(&s.Failed, 1)
		return errors.New("R18 guardian ready event failed")
	}
	policy := recordingPreviewRecovery{}
	for {
		now := rpTick()
		atomic.StoreInt64(&s.Heartbeat, now)
		armed := atomic.LoadUint64(&s.Armed) != 0
		if armed {
			atomic.StoreUint64(&s.Ack, atomic.LoadUint64(&s.Epoch))
		}
		alive := rpK("WaitForSingleObject", handles[1], 0) == 258
		terminal := atomic.LoadUint64(&s.NoFutureHide) != 0
		restore, exit := policy.action(alive, terminal, armed, atomic.LoadUint64(&s.Cancel) != 0, atomic.LoadUint64(&s.Epoch), now, atomic.LoadInt64(&s.Lease))
		if exit {
			return nil
		}
		if restore {
			atomic.OrUint64(&s.Failed, 1)
			restored, logErr := rpRestoreCursor(write)
			if logErr != nil {
				atomic.OrUint64(&s.Failed, 2)
			}
			if finished, reportErr := recordingPreviewRecoveryFinished(rpK("WaitForSingleObject", handles[1], 0) == 258, atomic.LoadUint64(&s.NoFutureHide) != 0, restored, logErr); finished {
				atomic.StoreUint64(&s.Armed, 0)
				return reportErr
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
}
