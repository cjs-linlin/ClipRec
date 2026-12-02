package main

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

// This observer never owns G1's input suppression or any product effect.
// Only button transitions (plus F2 in diagnostic mode) reach this queue;
// ordinary typing is ignored.
type recordingInputEvent struct {
	Kind        string
	X, Y        int32
	HasPoint    bool
	SystemTick  uint32
	Flags       uint32
	Received    time.Time
	DelayMillis uint32
	DelayValid  bool
	Epoch       uint64
}

type recordingInputBus struct {
	events  chan recordingInputEvent
	dropped atomic.Uint64
	epoch   atomic.Uint64
}

func newRecordingInputBus(capacity int) *recordingInputBus {
	if capacity < 1 {
		capacity = 1
	}
	return &recordingInputBus{events: make(chan recordingInputEvent, capacity)}
}

func (b *recordingInputBus) publish(e recordingInputEvent) {
	e.Epoch = b.epoch.Load()
	select {
	case b.events <- e:
	default:
		// Consumers must reject an incomplete session. Future effects must
		// cancel held state on loss rather than wait for a possibly lost up.
		b.dropped.Add(1)
		b.epoch.Add(1)
	}
}

// DWORD message times wrap after ~49.7 days. Unsigned subtraction handles
// that wrap; an age over 60s is not credible hook timing evidence.
func recordingInputAge(nowTick uint64, eventTick uint32) (uint32, bool) {
	age := uint32(nowTick) - eventTick
	return age, age <= 60000
}

type normalizedRecordingPoint struct {
	U float64 `json:"u"`
	V float64 `json:"v"`
}

// Both arguments are physical pixels. Do not multiply hook coordinates by
// monitor scale a second time. Outside events are rejected, never clamped.
func normalizeRecordingPoint(r PointRect, x, y int32) (normalizedRecordingPoint, bool) {
	if r.W <= 0 || r.H <= 0 {
		return normalizedRecordingPoint{}, false
	}
	dx, dy := int64(x)-int64(r.X), int64(y)-int64(r.Y)
	if dx < 0 || dy < 0 || dx >= int64(r.W) || dy >= int64(r.H) {
		return normalizedRecordingPoint{}, false
	}
	return normalizedRecordingPoint{float64(dx) / float64(r.W), float64(dy) / float64(r.H)}, true
}

// open/next/close run on one locked OS thread. quit must only post a wakeup,
// never wait for the owner. Fake backends keep tests off the user desktop.
type recordingInputBackend interface {
	open(*recordingInputBus) (uint32, error)
	next() (bool, error)
	quit(uint32) error
	close() error
}

type recordingInputObserver struct {
	bus      *recordingInputBus
	backend  recordingInputBackend
	threadID uint32
	done     chan struct{}
	mu       sync.Mutex
	quitSent bool
	err      error
}

func (o *recordingInputObserver) finished() bool {
	select {
	case <-o.done:
		return true
	default:
		return false
	}
}

func startRecordingInput(backend recordingInputBackend, capacity int) (*recordingInputObserver, error) {
	o := &recordingInputObserver{bus: newRecordingInputBus(capacity), backend: backend, done: make(chan struct{})}
	ready := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		// Let the short-lived owner OS thread terminate on return, including
		// failed native cleanup, rather than return a hooked thread to Go.
		defer close(o.done)
		id, err := backend.open(o.bus)
		if err != nil {
			// open rolls back any partially created native resources itself.
			ready <- err
			return
		}
		o.threadID = id
		ready <- nil
		for {
			more, readErr := backend.next()
			if readErr != nil || !more {
				err = readErr
				break
			}
		}
		closeErr := backend.close()
		o.mu.Lock()
		o.err = errors.Join(err, closeErr)
		o.mu.Unlock()
	}()
	if err := <-ready; err != nil {
		<-o.done
		return nil, err
	}
	return o, nil
}

func (o *recordingInputObserver) Close() error {
	o.mu.Lock()
	select {
	case <-o.done:
		err := o.err
		o.mu.Unlock()
		return err
	default:
	}
	if !o.quitSent {
		if err := o.backend.quit(o.threadID); err != nil {
			o.mu.Unlock()
			select {
			case <-o.done:
				return o.Close()
			default:
			}
			return fmt.Errorf("stop input thread: %w", err)
		}
		o.quitSent = true
	}
	o.mu.Unlock()
	select {
	case <-o.done:
		o.mu.Lock()
		defer o.mu.Unlock()
		return o.err
	case <-time.After(2 * time.Second):
		return errors.New("input thread has not stopped within 2s")
	}
}
