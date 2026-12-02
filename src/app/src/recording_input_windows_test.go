//go:build windows

package main

import (
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"
)

func TestRecordingLiveF2OwnershipAndStopDrain(t *testing.T) {
	recordingF2Owned.Store(false)
	t.Cleanup(func() { recordingF2Owned.Store(false) })
	var gate atomic.Bool
	gate.Store(true)
	n := &nativeRecordingInput{gate: &gate, policy: func() recordingClickPolicy {
		return recordingClickPolicy{Region: PointRect{-200, -100, 800, 600}, Toolbar: PointRect{20, 20, 100, 40}}
	}}
	n.enabled.Store(true)
	e := recordingInputEvent{Kind: "f2-down", HasPoint: true, X: 0, Y: 0, DelayValid: true}
	if consume, publish := n.ownF2(e); !consume || !publish {
		t.Fatal("in-region F2 not owned")
	}
	if consume, publish := n.ownF2(e); !consume || publish {
		t.Fatal("repeat restarted zoom")
	}
	injectedUp := e
	injectedUp.Kind, injectedUp.Flags = "f2-up", 0x10
	if consume, _ := n.ownF2(injectedUp); consume || !recordingF2Owned.Load() {
		t.Fatal("injected up released ownership")
	}
	gate.Store(false) // input observer may already be unhooked at stop.
	if !drainRecordingF2(0x71, true, false, 0) || !drainRecordingF2(0x71, false, true, 0) || recordingF2Owned.Load() {
		t.Fatal("main hook failed to drain physical up after stop")
	}
	gate.Store(true)
	n.f2Down, n.f2Owned = false, false
	e.X = -201
	if consume, _ := n.ownF2(e); consume {
		t.Fatal("outside F2 consumed")
	}
	e.X = 0
	if consume, _ := n.ownF2(e); consume {
		t.Fatal("moving into region activated held F2")
	}
	e.Kind = "f2-up"
	n.ownF2(e)
	e.Kind, e.X, e.Y = "f2-down", 25, 25
	if consume, _ := n.ownF2(e); consume {
		t.Fatal("toolbar F2 consumed")
	}
	e.Kind = "f2-up"
	n.ownF2(e)
	e.Kind, e.X, e.Y = "f2-down", 0, 0
	if consume, publish := n.ownF2(e); !consume || !publish {
		t.Fatal("fresh F2 did not rearm")
	}
	e.Kind = "f2-up"
	if consume, publish := n.ownF2(e); !consume || !publish || recordingF2Owned.Load() {
		t.Fatal("owned up lost")
	}
}

func TestRecordingLiveKnownG1ConsumptionIsExactAndOneShot(t *testing.T) {
	lastG1ConsumedRecordingInput.Store(nil)
	t.Cleanup(func() { lastG1ConsumedRecordingInput.Store(nil) })
	n := &nativeRecordingInput{bus: newRecordingInputBus(8)}
	n.enabled.Store(true)
	e := recordingInputEvent{Kind: "left-up", X: -140, Y: 240, SystemTick: 123, Received: time.Now()}
	lastG1ConsumedRecordingInput.Store(&g1ConsumedRecordingInput{owner: n, event: e})
	other := &nativeRecordingInput{}
	if takeG1RecordingInputConsumed(other, e) {
		t.Fatal("another session consumed marker")
	}
	wrong := e
	wrong.Flags = 1
	if takeG1RecordingInputConsumed(n, wrong) {
		t.Fatal("different native event consumed marker")
	}
	finishNativeRecordingInput(n, e, 1)
	if n.bus.epoch.Load() != 0 || len(n.bus.events) != 0 {
		t.Fatal("G1 consumption corrupted epoch or emitted feedback")
	}
	finishNativeRecordingInput(n, e, 1)
	if n.bus.epoch.Load() != 1 || n.suppressed.Load() != 1 {
		t.Fatal("unknown suppression was exempted")
	}
}

func TestRecordingLivePreheldF2DoesNotEnterCollectorThroughForward(t *testing.T) {
	recordingF2Owned.Store(false)
	t.Cleanup(func() { recordingF2Owned.Store(false); activeRecordingObserver.Store(nil) })
	var gate atomic.Bool
	gate.Store(true)
	c := zoomTestCollector()
	n := &nativeRecordingInput{bus: newRecordingInputBus(8), gate: &gate, f2Down: true,
		policy: func() recordingClickPolicy { return recordingClickPolicy{Region: c.region} }}
	n.enabled.Store(true)
	activeRecordingObserver.Store(n)
	down := zoomTestEvent(c, "f2-down", 1, 0, 0)
	if consumed, _ := n.ownF2(down); consumed {
		t.Fatal("preheld F2 claimed")
	}
	finishNativeRecordingInput(n, down, 0)
	if len(n.bus.events) != 0 || len(c.raw) != 0 {
		t.Fatal("forwarded repeat entered zoom")
	}
	up := zoomTestEvent(c, "f2-up", 1.1, 0, 0)
	n.ownF2(up)
	finishNativeRecordingInput(n, up, 0)
	zoomTestSend(c, <-n.bus.events)
	fresh := zoomTestEvent(c, "f2-down", 1.2, 0, 0)
	consumed, publish := n.ownF2(fresh)
	if !consumed || !publish {
		t.Fatal("physical release did not rearm ownership")
	}
	n.bus.publish(fresh)
	zoomTestSend(c, <-n.bus.events)
	if len(c.raw) != 1 || !c.held {
		t.Fatal("fresh physical press did not enter collector")
	}
}

// All native operations here are fake except reading our own thread ID.
func fakeRecordingInputAPI() (recordingInputWin32, chan struct{}, *[]string) {
	wake := make(chan struct{}, 1)
	order := []string{}
	api := recordingInputWin32{
		dpi: func() (func(), string, error) {
			order = append(order, "dpi")
			return func() { order = append(order, "restore") }, "fake-pmv2", nil
		},
		queue: func() uint32 { order = append(order, "queue"); return uint32(call(pRecordingThread)) },
		install: func(kind int, _ uintptr) (uintptr, error) {
			if kind == 14 {
				order = append(order, "mouse")
			} else {
				order = append(order, "keyboard")
			}
			return uintptr(kind), nil
		},
		unhook: func(h uintptr) error {
			if h == 14 {
				order = append(order, "unmouse")
			} else {
				order = append(order, "unkeyboard")
			}
			return nil
		},
		next: func() (bool, error) { <-wake; return false, nil },
		quit: func(uint32) error { wake <- struct{}{}; return nil },
	}
	return api, wake, &order
}
func TestFoundationInputABIAndFiltering(t *testing.T) {
	if unsafe.Sizeof(observedMouseInput{}) != 32 || unsafe.Offsetof(observedMouseInput{}.ExtraInfo) != 24 ||
		unsafe.Sizeof(observedKeyboardInput{}) != 24 || unsafe.Offsetof(observedKeyboardInput{}.ExtraInfo) != 16 {
		t.Fatal("invalid x64 hook ABI")
	}
	mouse := observedMouseInput{Point: winPoint{-1500, 240}, Tick: 123, Flags: 1}
	if _, ok := decodeRecordingMouse(-1, WM_LBUTTONDOWN, mouse); ok {
		t.Fatal("negative nCode was processed")
	}
	if _, ok := decodeRecordingMouse(0, WM_MOUSEMOVE, mouse); ok {
		t.Fatal("unrequested mouse moves captured")
	}
	e, ok := decodeRecordingMouse(0, WM_LBUTTONDOWN, mouse)
	if !ok || e.X != -1500 || e.SystemTick != 123 || e.Flags != 1 {
		t.Fatal("mouse fields lost")
	}
	for key := uint32(0); key < 256; key++ {
		_, ok := decodeRecordingKeyboard(0, WM_KEYDOWN, observedKeyboardInput{Key: key})
		if ok != (key == 0x71) {
			t.Fatalf("ordinary key %d recorded", key)
		}
	}
	if _, ok := decodeRecordingKeyboard(-1, WM_KEYDOWN, observedKeyboardInput{Key: 0x71}); ok {
		t.Fatal("negative keyboard nCode processed")
	}
}
func TestFoundationPartialInstallRollsBack(t *testing.T) {
	api, _, order := fakeRecordingInputAPI()
	install := api.install
	api.install = func(kind int, cb uintptr) (uintptr, error) {
		if kind == 13 {
			return 0, errors.New("denied")
		}
		return install(kind, cb)
	}
	n := &nativeRecordingInput{api: api}
	if _, err := startRecordingInput(n, 1); err == nil {
		t.Fatal("partial failure accepted")
	}
	if !reflect.DeepEqual(*order, []string{"dpi", "queue", "mouse", "unmouse", "restore"}) || activeRecordingObserver.Load() != nil {
		t.Fatalf("partial resources survived: %v", *order)
	}
}
func TestFoundationDedicatedThreadAndIdempotentStop(t *testing.T) {
	api, _, order := fakeRecordingInputAPI()
	var threadIDs []uint32
	check := func() { threadIDs = append(threadIDs, uint32(call(pRecordingThread))) }
	origDPI, origNext, origClose := api.dpi, api.next, api.unhook
	api.dpi = func() (func(), string, error) { check(); return origDPI() }
	api.next = func() (bool, error) { check(); return origNext() }
	api.unhook = func(h uintptr) error { check(); return origClose(h) }
	n := &nativeRecordingInput{api: api}
	o, err := startRecordingInput(n, 4)
	if err != nil {
		t.Fatal(err)
	}
	originalBus := n.bus
	if duplicate, err := startRecordingInput(n, 2); err == nil || duplicate != nil {
		t.Fatal("duplicate start accepted")
	}
	if n.bus != originalBus || n.bus != o.bus {
		t.Fatal("rejected duplicate start replaced the live queue")
	}
	var group sync.WaitGroup
	for i := 0; i < 5; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			if err := o.Close(); err != nil {
				t.Error(err)
			}
		}()
	}
	group.Wait()
	for _, id := range threadIDs {
		if id != o.threadID {
			t.Fatalf("thread changed: %v", threadIDs)
		}
	}
	if !reflect.DeepEqual(*order, []string{"dpi", "queue", "mouse", "keyboard", "unkeyboard", "unmouse", "restore"}) {
		t.Fatalf("lifecycle: %v", *order)
	}
	if activeRecordingObserver.Load() != nil {
		t.Fatal("observer survived stop")
	}
	// A second session must not inherit resources or events from the first.
	api, _, _ = fakeRecordingInputAPI()
	second, err := startRecordingInput(&nativeRecordingInput{api: api}, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if len(second.bus.events) != 0 {
		t.Fatal("stale events entered new session")
	}
}
func TestFoundationDPIAndReadFailuresAreVisible(t *testing.T) {
	api, _, _ := fakeRecordingInputAPI()
	api.dpi = func() (func(), string, error) { return nil, "failed", errors.New("dpi") }
	if _, err := startRecordingInput(&nativeRecordingInput{api: api}, 1); err == nil {
		t.Fatal("DPI failure hidden")
	}
	api, _, _ = fakeRecordingInputAPI()
	api.next = func() (bool, error) { return false, errors.New("GetMessage") }
	o, err := startRecordingInput(&nativeRecordingInput{api: api}, 1)
	if err != nil {
		t.Fatal(err)
	}
	<-o.done
	if err := o.Close(); err == nil {
		t.Fatal("message loop failure hidden")
	}
}
func TestFoundationMarkerAndCaptureContract(t *testing.T) {
	first, second := foundationMarkerPixels(false), foundationMarkerPixels(true)
	for i := 0; i < len(first); i += 4 {
		if first[i] > first[i+3] || first[i+1] > first[i+3] || first[i+2] > first[i+3] {
			t.Fatal("invalid premultiplied alpha")
		}
	}
	if first[3] != 0 || first[(32*64+32)*4+3] != 255 {
		t.Fatal("marker alpha contract changed")
	}
	pixel := func(data []byte) []byte { i := (32*64 + 32) * 4; return []byte{data[i+2], data[i+1], data[i]} }
	if foundationColorIndex(append(pixel(first), pixel(second)...), true) != 1 {
		t.Fatal("transition detection failed")
	}
}
