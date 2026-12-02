//go:build windows

package main

import (
	"errors"
	"fmt"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

type observedMouseInput struct {
	Point                  winPoint
	MouseData, Flags, Tick uint32
	ExtraInfo              uintptr
}
type observedKeyboardInput struct {
	Key, Scan, Flags, Tick uint32
	ExtraInfo              uintptr
}

type recordingInputWin32 struct {
	dpi     func() (func(), string, error)
	queue   func() uint32
	install func(int, uintptr) (uintptr, error)
	unhook  func(uintptr) error
	next    func() (bool, error)
	quit    func(uint32) error
	forward func(int32, uintptr, uintptr) uintptr
	f2Held  func() bool
}

type nativeRecordingInput struct {
	api                                recordingInputWin32
	bus                                *recordingInputBus
	mouse, keyboard                    uintptr
	restoreDPI                         func()
	awareness                          string
	threadID                           uint32
	enabled                            atomic.Bool
	mouseOnly                          bool
	gate                               *atomic.Bool
	policy                             func() recordingClickPolicy
	f2Down, f2Owned                    bool // input owner's locked OS thread only.
	callbacks, suppressed, wrongThread atomic.Uint64
	maxChainNanos                      atomic.Int64
}

var activeRecordingObserver atomic.Pointer[nativeRecordingInput]
var recordingF2Owned atomic.Bool // the main hook drains an owned up after stop.

type g1ConsumedRecordingInput struct {
	owner *nativeRecordingInput
	event recordingInputEvent
}

var lastG1ConsumedRecordingInput atomic.Pointer[g1ConsumedRecordingInput]

// G1 is downstream of the recording observer. Mark the exact native event,
// not the placement model's synthetic (0,0) release coordinates.
func markG1RecordingInputConsumed(message, data uintptr) {
	n := activeRecordingObserver.Load()
	if n == nil || data == 0 {
		return
	}
	event, ok := decodeRecordingMouse(0, message, *(*observedMouseInput)(unsafe.Pointer(data)))
	if ok {
		lastG1ConsumedRecordingInput.Store(&g1ConsumedRecordingInput{owner: n, event: event})
	}
}

func takeG1RecordingInputConsumed(n *nativeRecordingInput, event recordingInputEvent) bool {
	marked := lastG1ConsumedRecordingInput.Load()
	if marked == nil || marked.owner != n || marked.event.Kind != event.Kind ||
		marked.event.SystemTick != event.SystemTick || marked.event.X != event.X ||
		marked.event.Y != event.Y || marked.event.Flags != event.Flags {
		return false
	}
	return lastG1ConsumedRecordingInput.CompareAndSwap(marked, nil)
}

func drainRecordingF2(key uint32, down, up bool, flags uint32) bool {
	if key != 0x71 || flags&0x10 != 0 || (!down && !up) || !recordingF2Owned.Load() {
		return false
	}
	if up {
		recordingF2Owned.Store(false)
	}
	return true
}

// Consume F2 only when a physical press starts inside the recording. Repeats
// cannot begin a zoom after entering the region with F2 already held.
func (n *nativeRecordingInput) ownF2(event recordingInputEvent) (consume, publish bool) {
	if event.Flags&0x10 != 0 {
		return false, false
	}
	if event.Kind == "f2-up" {
		owned := recordingF2Owned.Swap(false)
		ours := n.f2Owned
		n.f2Down, n.f2Owned = false, false
		return owned, owned && ours && n.enabled.Load() && (n.gate == nil || n.gate.Load())
	}
	if event.Kind != "f2-down" {
		return false, false
	}
	if recordingF2Owned.Load() {
		n.f2Down = true
		return true, false
	}
	if n.f2Down {
		return false, false
	}
	n.f2Down = true
	if !n.enabled.Load() || n.gate == nil || !n.gate.Load() || n.policy == nil || !event.HasPoint || !event.DelayValid {
		return false, false
	}
	policy := n.policy()
	if !containsPhysicalPoint(policy.Region, event.X, event.Y) || containsPhysicalPoint(policy.Toolbar, event.X, event.Y) {
		return false, false
	}
	n.f2Owned = true
	recordingF2Owned.Store(true)
	return true, true
}

var observeMouseCallback = syscall.NewCallback(observeRecordingMouse)
var observeKeyboardCallback = syscall.NewCallback(observeRecordingKeyboard)
var pRecordingTick = kernel32.NewProc("GetTickCount64")
var pRecordingThread = kernel32.NewProc("GetCurrentThreadId")
var pRecordingPhysicalCursor = user32.NewProc("GetPhysicalCursorPos")

func (n *nativeRecordingInput) inputDiagnostics() (uint64, uint64, uint64, float64) {
	return n.callbacks.Load(), n.suppressed.Load(), n.wrongThread.Load(), float64(n.maxChainNanos.Load()) / 1e6
}

func recordingNativeError(operation string, err error) error {
	if err == nil || err == syscall.Errno(0) {
		return fmt.Errorf("%s failed", operation)
	}
	return fmt.Errorf("%s: %w", operation, err)
}

func nativeRecordingInputAPI() recordingInputWin32 {
	return recordingInputWin32{
		f2Held: func() bool { return call(user32.NewProc("GetAsyncKeyState"), 0x71)&0x8000 != 0 },
		dpi: func() (func(), string, error) {
			set := user32.NewProc("SetThreadDpiAwarenessContext")
			if err := set.Find(); err != nil {
				return nil, "unavailable", err
			}
			old, _, err := set.Call(^uintptr(3)) // PER_MONITOR_AWARE_V2 (-4).
			if old == 0 {
				return nil, "failed", recordingNativeError("set input DPI", err)
			}
			restore := func() { set.Call(old) }
			current := call(user32.NewProc("GetThreadDpiAwarenessContext"))
			if call(user32.NewProc("AreDpiAwarenessContextsEqual"), current, ^uintptr(3)) == 0 {
				restore()
				return nil, "not-per-monitor-v2", errors.New("input DPI context could not be verified")
			}
			return restore, "per-monitor-v2", nil
		},
		queue: func() uint32 {
			var message winMSG
			call(user32.NewProc("PeekMessageW"), uintptr(unsafe.Pointer(&message)), 0, 0, 0, 0)
			return uint32(call(kernel32.NewProc("GetCurrentThreadId")))
		},
		install: func(kind int, callback uintptr) (uintptr, error) {
			hook, _, err := pSetWindowsHookEx.Call(uintptr(kind), callback, call(pGetModuleHandle, 0), 0)
			if hook == 0 {
				return 0, recordingNativeError("install recording observer", err)
			}
			return hook, nil
		},
		unhook: func(hook uintptr) error {
			if hook == 0 {
				return nil
			}
			ok, _, err := pUnhookWindowsHookEx.Call(hook)
			if ok == 0 {
				return recordingNativeError("unhook recording observer", err)
			}
			return nil
		},
		next: func() (bool, error) {
			var message winMSG
			value, _, err := pGetMessage.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
			if int32(value) < 0 {
				return false, recordingNativeError("input GetMessage", err)
			}
			if value == 0 {
				return false, nil
			}
			call(pTranslateMessage, uintptr(unsafe.Pointer(&message)))
			call(pDispatchMessage, uintptr(unsafe.Pointer(&message)))
			return true, nil
		},
		quit: func(id uint32) error {
			ok, _, err := user32.NewProc("PostThreadMessageW").Call(uintptr(id), 0x0012, 0, 0) // WM_QUIT.
			if ok == 0 {
				return recordingNativeError("input PostThreadMessage", err)
			}
			return nil
		},
	}
}

func (n *nativeRecordingInput) open(bus *recordingInputBus) (uint32, error) {
	if !activeRecordingObserver.CompareAndSwap(nil, n) {
		return 0, errors.New("a recording observer is already active")
	}
	n.bus = bus
	fail := func(err error) (uint32, error) { return 0, errors.Join(err, n.close()) }
	var err error
	n.restoreDPI, n.awareness, err = n.api.dpi()
	if err != nil {
		return fail(err)
	}
	id := n.api.queue() // Queue exists before either hook or the ready handshake.
	if id == 0 {
		return fail(errors.New("input message queue has no thread id"))
	}
	n.threadID = id
	if n.api.f2Held != nil {
		n.f2Down = n.api.f2Held()
	}
	n.enabled.Store(true)
	n.mouse, err = n.api.install(14, observeMouseCallback)
	if err != nil {
		return fail(err)
	}
	if !n.mouseOnly {
		n.keyboard, err = n.api.install(13, observeKeyboardCallback)
		if err != nil {
			return fail(err)
		}
	}
	return id, nil
}
func (n *nativeRecordingInput) next() (bool, error)  { return n.api.next() }
func (n *nativeRecordingInput) quit(id uint32) error { return n.api.quit(id) }
func (n *nativeRecordingInput) close() error {
	// Callbacks have process lifetime and never hold a pointer into UI state.
	// No new events are published after this owner's message loop exits.
	n.enabled.Store(false)
	var result error
	for _, hook := range []uintptr{n.keyboard, n.mouse} {
		if hook != 0 {
			result = errors.Join(result, n.api.unhook(hook))
		}
	}
	n.keyboard, n.mouse = 0, 0
	if n.restoreDPI != nil {
		n.restoreDPI()
		n.restoreDPI = nil
	}
	activeRecordingObserver.CompareAndSwap(n, nil)
	return result
}

func decodeRecordingMouse(code int32, message uintptr, data observedMouseInput) (recordingInputEvent, bool) {
	if code < 0 {
		return recordingInputEvent{}, false
	}
	kind := ""
	switch message {
	case WM_LBUTTONDOWN:
		kind = "left-down"
	case WM_LBUTTONUP:
		kind = "left-up"
	case 0x0204:
		kind = "right-down"
	case WM_RBUTTONUP:
		kind = "right-up"
	default:
		return recordingInputEvent{}, false
	}
	return recordingInputEvent{Kind: kind, X: data.Point.X, Y: data.Point.Y, HasPoint: true, SystemTick: data.Tick, Flags: data.Flags}, true
}
func decodeRecordingKeyboard(code int32, message uintptr, data observedKeyboardInput) (recordingInputEvent, bool) {
	if code < 0 || data.Key != 0x71 {
		return recordingInputEvent{}, false
	} // F2 only; no text capture.
	kind := ""
	switch message {
	case 0x0100, 0x0104:
		kind = "f2-down"
	case 0x0101, 0x0105:
		kind = "f2-up"
	default:
		return recordingInputEvent{}, false
	}
	return recordingInputEvent{Kind: kind, SystemTick: data.Tick, Flags: data.Flags}, true
}
func prepareNativeRecordingInput(event recordingInputEvent) recordingInputEvent {
	event.Received = time.Now() // Go's monotonic clock uses QPC on Windows.
	tick := uint64(call(pRecordingTick))
	event.DelayMillis, event.DelayValid = recordingInputAge(tick, event.SystemTick)
	return event
}
func forwardRecordingInput(n *nativeRecordingInput, code int32, message, data uintptr) uintptr {
	if n != nil && n.api.forward != nil {
		return n.api.forward(code, message, data)
	}
	return call(pCallNextHookEx, 0, uintptr(code), message, data)
}
func finishNativeRecordingInput(n *nativeRecordingInput, event recordingInputEvent, result uintptr) {
	elapsed := time.Since(event.Received).Nanoseconds()
	for previous := n.maxChainNanos.Load(); elapsed > previous; previous = n.maxChainNanos.Load() {
		if n.maxChainNanos.CompareAndSwap(previous, elapsed) {
			break
		}
	}
	if result != 0 {
		if takeG1RecordingInputConsumed(n, event) {
			return
		}
		n.suppressed.Add(1)
		n.bus.epoch.Add(1)
		return
	}
	if n.policy != nil && event.Kind == "f2-down" {
		// Production F2-down reaches zoom only through ownF2. A forwarded
		// repeat may belong to a key already held before recording started.
		return
	}
	if n.enabled.Load() && (n.gate == nil || n.gate.Load()) && activeRecordingObserver.Load() == n {
		n.bus.publish(event)
	}
}
func recordingInputOwner(n *nativeRecordingInput) bool {
	if n == nil || !n.enabled.Load() {
		return false
	}
	n.callbacks.Add(1)
	if n.threadID != uint32(call(pRecordingThread)) {
		n.wrongThread.Add(1)
		return false
	}
	return true
}
func observeRecordingMouse(code int32, message, data uintptr) uintptr {
	n := activeRecordingObserver.Load()
	var event recordingInputEvent
	ok := false
	if code >= 0 && data != 0 && recordingInputOwner(n) {
		event, ok = decodeRecordingMouse(code, message, *(*observedMouseInput)(unsafe.Pointer(data)))
		if ok {
			event = prepareNativeRecordingInput(event)
		}
	}
	result := forwardRecordingInput(n, code, message, data)
	if ok {
		finishNativeRecordingInput(n, event, result)
	}
	return result
}
func observeRecordingKeyboard(code int32, message, data uintptr) uintptr {
	n := activeRecordingObserver.Load()
	var event recordingInputEvent
	ok := false
	if code >= 0 && data != 0 && recordingInputOwner(n) {
		event, ok = decodeRecordingKeyboard(code, message, *(*observedKeyboardInput)(unsafe.Pointer(data)))
		if ok {
			if event.Kind == "f2-down" {
				var point winPoint
				if call(pRecordingPhysicalCursor, uintptr(unsafe.Pointer(&point))) != 0 {
					event.X, event.Y, event.HasPoint = point.X, point.Y, true
				}
			}
			event = prepareNativeRecordingInput(event)
			if consume, publish := n.ownF2(event); consume {
				if publish {
					n.bus.publish(event)
				}
				return 1 // ours, not an unknown downstream suppression/epoch.
			}
		}
	}
	result := forwardRecordingInput(n, code, message, data)
	if ok {
		finishNativeRecordingInput(n, event, result)
	}
	return result
}
