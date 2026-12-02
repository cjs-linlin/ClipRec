//go:build windows

package main

import (
	"errors"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestPausedFeedbackOwnerCanRetireBeforeLateNotification(t *testing.T) {
	previous := currentClickFeedback
	defer func() { currentClickFeedback = previous }()
	old := newRecordingClickSession(10, recordingClickPolicy{})
	close(old.done)
	currentClickFeedback = old
	if !clickFeedbackIdle() || currentClickFeedback != nil {
		t.Fatal("completed paused owner still occupies the session slot")
	}
	next := newRecordingClickSession(11, recordingClickPolicy{})
	currentClickFeedback = next
	finishRecordingClickFeedback(10)
	if currentClickFeedback != next || clickFeedbackIdle() {
		t.Fatal("late prior completion cleared the resumed owner")
	}
}

// Invoke only our own ABI trampoline with a fake downstream function.
// This never installs a hook, enters the system chain or sends OS input.
func TestClickNativeTrampolineHonorsDownstreamAndDisarm(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var forwarded atomic.Uint64
	var result uintptr
	n := &nativeRecordingInput{bus: newRecordingInputBus(8), threadID: uint32(call(pRecordingThread))}
	n.api.forward = func(int32, uintptr, uintptr) uintptr { forwarded.Add(1); return result }
	n.enabled.Store(true)
	if !activeRecordingObserver.CompareAndSwap(nil, n) {
		t.Fatal("observer already active")
	}
	defer activeRecordingObserver.CompareAndSwap(n, nil)
	data := observedMouseInput{Point: winPoint{-100, 80}, Tick: uint32(call(pRecordingTick))}
	var pin runtime.Pinner
	pin.Pin(&data)
	defer pin.Unpin()
	pointer := uintptr(unsafe.Pointer(&data))
	ret, _, _ := syscall.SyscallN(observeMouseCallback, 0, WM_LBUTTONDOWN, pointer)
	if ret != 0 || len(n.bus.events) != 1 {
		t.Fatalf("native callback did not publish on installing thread; wrongThread=%d", n.wrongThread.Load())
	}
	event := <-n.bus.events
	if event.X != -100 || event.Y != 80 || event.Kind != "left-down" {
		t.Fatal("ABI event copy changed")
	}
	result = 1
	ret, _, _ = syscall.SyscallN(observeMouseCallback, 0, WM_LBUTTONDOWN, pointer)
	if ret != 1 || len(n.bus.events) != 0 || n.bus.epoch.Load() != 1 {
		t.Fatal("G1 swallowed click leaked into feedback")
	}
	result = 0
	var gate atomic.Bool
	n.gate = &gate
	syscall.SyscallN(observeMouseCallback, 0, WM_LBUTTONDOWN, pointer)
	if len(n.bus.events) != 0 {
		t.Fatal("disarmed callback published")
	}
	result = 7
	ret, _, _ = syscall.SyscallN(observeMouseCallback, uintptr(uint32(0xffffffff)), WM_LBUTTONDOWN, 1)
	if ret != 7 || forwarded.Load() != 4 {
		t.Fatal("negative nCode was not forwarded unchanged")
	}
}

type fakeClickBackend struct {
	closed              chan struct{}
	painted             chan struct{}
	owner               uint32
	mismatch            atomic.Bool
	paints              atomic.Uint64
	failOpen, failPaint bool
}

func (b *fakeClickBackend) sameThread() {
	if b.owner != uint32(call(pRecordingThread)) {
		b.mismatch.Store(true)
	}
}
func (b *fakeClickBackend) open() (uint32, int64, int64, error) {
	b.owner = uint32(call(pRecordingThread))
	if b.failOpen {
		return 0, 0, 0, errors.New("open")
	}
	return 500, 4, 4, nil
}
func (b *fakeClickBackend) paint(int, recordingClickPulse, []byte) error {
	b.sameThread()
	b.paints.Add(1)
	select {
	case b.painted <- struct{}{}:
	default:
	}
	if b.failPaint {
		return errors.New("paint")
	}
	return nil
}
func (b *fakeClickBackend) hide(int)     { b.sameThread() }
func (b *fakeClickBackend) pump() error  { b.sameThread(); return nil }
func (b *fakeClickBackend) close() error { b.sameThread(); close(b.closed); return nil }
func newFakeClickBackend() *fakeClickBackend {
	return &fakeClickBackend{closed: make(chan struct{}), painted: make(chan struct{}, 1)}
}
func awaitClick(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for fake owner")
		}
		time.Sleep(time.Millisecond)
	}
}
func TestClickStopDoesNotWaitOnUIAndClosesVisualsFirst(t *testing.T) {
	api, wake, _ := fakeRecordingInputAPI()
	uiRelease := make(chan struct{})
	api.next = func() (bool, error) { <-uiRelease; <-wake; return false, nil }
	s := newRecordingClickSession(1, clickTestPolicy())
	n := &nativeRecordingInput{api: api, mouseOnly: true, gate: &s.gate}
	b := newFakeClickBackend()
	go s.run(b, n)
	awaitClick(t, func() bool { return n.enabled.Load() })
	n.bus.publish(clickTestEvent("left-down", 10, 0, 0, time.Now()))
	select {
	case <-b.painted:
	case <-time.After(time.Second):
		t.Fatal("fake renderer never painted")
	}
	start := time.Now()
	s.requestStop()
	if time.Since(start) > 20*time.Millisecond {
		t.Fatal("UI stop waited for hook chain")
	}
	select {
	case <-b.closed:
	case <-time.After(time.Second):
		t.Fatal("visuals not removed before joining input")
	}
	if s.finished() {
		t.Fatal("session reported done before input owner exit")
	}
	close(uiRelease)
	select {
	case <-s.done:
	case <-time.After(time.Second):
		t.Fatal("session did not finish")
	}
	if b.mismatch.Load() || !s.result.Started || s.result.Metrics.Singles != 1 {
		t.Fatalf("owner/lifecycle: %+v", s.result)
	}
}
func TestClickLifecycleFailureAndRetryKeepOwnership(t *testing.T) {
	for _, phase := range []string{"cancel-before-open", "input-install", "paint", "quit-retry"} {
		t.Run(phase, func(t *testing.T) {
			api, _, _ := fakeRecordingInputAPI()
			b := newFakeClickBackend()
			s := newRecordingClickSession(1, clickTestPolicy())
			var quits atomic.Int32
			if phase == "input-install" {
				api.install = func(int, uintptr) (uintptr, error) { return 0, errors.New("install") }
			}
			if phase == "quit-retry" {
				quit := api.quit
				api.quit = func(id uint32) error {
					if quits.Add(1) == 1 {
						return errors.New("busy")
					}
					return quit(id)
				}
			}
			if phase == "paint" {
				b.failPaint = true
			}
			if phase == "cancel-before-open" {
				s.requestStop()
			}
			n := &nativeRecordingInput{api: api, mouseOnly: true, gate: &s.gate}
			go s.run(b, n)
			if phase == "paint" || phase == "quit-retry" {
				awaitClick(t, func() bool { return n.enabled.Load() })
				if phase == "paint" {
					n.bus.publish(clickTestEvent("left-down", 10, 0, 0, time.Now()))
				} else {
					s.requestStop()
				}
			}
			select {
			case <-s.done:
			case <-time.After(2 * time.Second):
				t.Fatal("owner did not drain")
			}
			if phase == "input-install" || phase == "paint" {
				if s.result.Error == "" {
					t.Fatal("failure hidden")
				}
			}
			if phase == "quit-retry" && quits.Load() < 2 {
				t.Fatal("failed stop was not retried")
			}
			if activeRecordingObserver.Load() != nil || s.gate.Load() {
				t.Fatal("active state survived cleanup")
			}
		})
	}
}
func TestClickOldCompletionCannotClearNewSession(t *testing.T) {
	previous, closing := currentClickFeedback, closingForClickFeedback
	defer func() { currentClickFeedback, closingForClickFeedback = previous, closing }()
	s := newRecordingClickSession(9, clickTestPolicy())
	close(s.done)
	currentClickFeedback = s
	closingForClickFeedback = false
	finishRecordingClickFeedback(8)
	if currentClickFeedback != s {
		t.Fatal("old completion cleared new session")
	}
	finishRecordingClickFeedback(9)
	if currentClickFeedback != nil {
		t.Fatal("completed matching session not reaped")
	}
}
func TestClickManualProfileDoesNotUseDefaultFolders(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CLIPREC_MANUAL_ROOT", root)
	a, err := newRecordingDesktopApp()
	if err != nil {
		t.Fatal(err)
	}
	if a.recordings != filepath.Join(root, "Recordings") || a.exports != filepath.Join(root, "exports") {
		t.Fatal("profile escaped manual root")
	}
	t.Setenv("CLIPREC_MANUAL_ROOT", "relative")
	if _, err := newRecordingDesktopApp(); err == nil {
		t.Fatal("relative profile accepted")
	}
}
func TestClickConcurrentStopIsIdempotent(t *testing.T) {
	s := newRecordingClickSession(1, clickTestPolicy())
	var group sync.WaitGroup
	for i := 0; i < 20; i++ {
		group.Add(1)
		go func() { defer group.Done(); s.requestStop() }()
	}
	group.Wait()
	if s.gate.Load() {
		t.Fatal("concurrent stop left armed state")
	}
}
