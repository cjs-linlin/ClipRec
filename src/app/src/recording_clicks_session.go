package main

import (
	"errors"
	"log"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

type recordingClickBackend interface {
	open() (uint32, int64, int64, error)
	pump() error
	close() error
}

// Native visuals have one publication per frame. The per-slot protocol stays
// available for the existing pure fake backends and their lifecycle tests.
type recordingClickSlotBackend interface {
	paint(int, recordingClickPulse, []byte) error
	hide(int)
}
type recordingFrameCompositor interface {
	compose(recordingClickPolicy, [clickPoolSize]recordingClickPulse, time.Time) error
}

const recordingVisualFrameInterval = time.Second / 60

// Only the UI/hook owner publishes; the compositor only reads immutable values.
// All geometry remains integer source-screen pixels, so normal/F2 capture use
// the exact same anchor and no animation introduces coordinate drift.
type recordingAnnotationSnapshot struct {
	Region, Bounds PointRect
	Arrow          recordingArrow
	Kind           annotationKind
	Born           time.Time
	Held, Visible  bool
}

var recordingAnnotationState atomic.Pointer[recordingAnnotationSnapshot]

type recordingClickResult struct {
	Session                                                   uint64
	Started                                                   bool
	Metrics                                                   recordingClickMetrics
	QueueDropped, HookCallbacks, ChainSuppressed, WrongThread uint64
	MaxChainMillis                                            float64
	Frames                                                    uint64
	Error                                                     string
}

type recordingPreviewOwner interface {
	Stop()
	Done() <-chan struct{}
}
type recordingClickSession struct {
	id           uint64
	gate         atomic.Bool
	policy       atomic.Pointer[recordingClickPolicy]
	stop, done   chan struct{}
	once         sync.Once
	result       recordingClickResult
	notify       func(uint64)
	persist      func(recordingClickResult)
	zoom         *recordingZoomCapture
	startPreview func(PointRect, func(time.Time) recordingPreviewFrame, func(), func(error)) recordingPreviewOwner
}

func newRecordingClickSession(id uint64, policy recordingClickPolicy) *recordingClickSession {
	s := &recordingClickSession{id: id, stop: make(chan struct{}), done: make(chan struct{})}
	s.policy.Store(&policy)
	s.gate.Store(true)
	return s
}
func (s *recordingClickSession) requestStop() {
	s.gate.Store(false)
	if s.zoom != nil {
		s.zoom.sealInput(time.Now())
	}
	s.once.Do(func() { close(s.stop) })
}
func (s *recordingClickSession) finished() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// The caller's UI thread never joins this worker. It continues pumping G1
// callbacks while the renderer owner joins the independent input owner.
func (s *recordingClickSession) run(backend recordingClickBackend, input recordingInputBackend) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	result := recordingClickResult{Session: s.id}
	var model recordingClickModel
	var observer *recordingInputObserver
	var preview recordingPreviewOwner
	var runErr error
	opened := false
	defer func() {
		s.gate.Store(false)
		if preview != nil {
			preview.Stop()
		}
		if s.zoom != nil {
			reason := ""
			if runErr != nil {
				reason = "input feedback stopped: " + runErr.Error()
			}
			s.zoom.collector.stop(time.Now(), reason)
		}
		// Remove visuals before any potentially slow hook-chain shutdown.
		if opened {
			runErr = errors.Join(runErr, backend.close())
		}
		if preview != nil {
			<-preview.Done()
		}
		if observer != nil {
			for {
				err := observer.Close()
				if observer.finished() {
					runErr = errors.Join(runErr, err)
					break
				}
				// A failed post/timeout is not completion. Keep the session
				// slot occupied and retry, without blocking the UI pump.
				time.Sleep(25 * time.Millisecond)
			}
			result.QueueDropped = observer.bus.dropped.Load()
			if native, ok := input.(recordingInputDiagnostics); ok {
				result.HookCallbacks, result.ChainSuppressed, result.WrongThread, result.MaxChainMillis = native.inputDiagnostics()
			}
		}
		result.Metrics = model.metrics
		if runErr != nil {
			result.Error = runErr.Error()
		}
		s.result = result
		if s.persist != nil {
			s.persist(result)
		}
		close(s.done)
		if s.notify != nil {
			s.notify(s.id)
		}
	}()
	if !s.gate.Load() {
		return
	}
	millis, width, height, err := backend.open()
	if err != nil {
		runErr = err
		return
	}
	opened = true
	model.doubleMillis, model.doubleWidth, model.doubleHeight = millis, width, height
	if !s.gate.Load() {
		return
	}
	observer, err = startRecordingInput(input, 256)
	if err != nil {
		runErr = err
		return
	}
	if s.zoom != nil {
		s.zoom.inputBus.Store(observer.bus)
	}
	if s.zoom != nil && s.startPreview != nil {
		preview = s.startPreview(s.zoom.collector.region, func(now time.Time) recordingPreviewFrame {
			frame := s.zoom.collector.previewFrame(now)
			frame.Toolbar = s.policy.Load().Toolbar
			return frame
		}, func() { s.zoom.collector.cancelPreview(time.Now()) }, func(err error) {
			log.Printf("recording live preview: %v", err)
			s.zoom.previewFailed(err)
		})
	}
	result.Started = true
	// Input updates state only. A fixed owner-thread cadence coalesces bursts
	// into a single publication and also advances annotation fades without UI
	// timers or cross-thread reads of toolbarState.
	ticker := time.NewTicker(recordingVisualFrameInterval)
	defer ticker.Stop()
	pixels := make([]byte, clickSurfaceSize*clickSurfaceSize*4)
	render := func(now time.Time) error {
		if !s.gate.Load() {
			return nil
		}
		model.prune(now)
		if compositor, ok := backend.(recordingFrameCompositor); ok {
			if err := compositor.compose(*s.policy.Load(), model.pulses, now); err != nil {
				return err
			}
			result.Frames++
			return backend.pump()
		}
		slots, ok := backend.(recordingClickSlotBackend)
		if !ok {
			return errors.New("recording feedback has no frame compositor")
		}
		for slot, pulse := range model.pulses {
			if renderRecordingClick(pulse, s.policy.Load().Region, now, pixels) {
				if !s.gate.Load() {
					return nil
				}
				if err := slots.paint(slot, pulse, pixels); err != nil {
					return err
				}
			} else {
				slots.hide(slot)
			}
		}
		result.Frames++
		return backend.pump()
	}
	for s.gate.Load() {
		select {
		case <-s.stop:
			return
		case <-observer.done:
			runErr = errors.New("click input thread stopped unexpectedly")
			return
		case event := <-observer.bus.events:
			model.observeEpoch(observer.bus.epoch.Load())
			if s.zoom != nil {
				s.zoom.collector.observeEpoch(observer.bus.epoch.Load(), time.Now())
			}
			if !s.gate.Load() {
				return
			}
			// F2 is independent of mouse pairing. Even filtered F2 messages
			// must not reset the accepted stage-3 double-click candidate.
			if event.Kind == "f2-down" || event.Kind == "f2-up" {
				if s.zoom != nil {
					s.zoom.collector.input(event, *s.policy.Load(), time.Now())
				}
				continue
			}
			model.input(event, *s.policy.Load(), time.Now())
		case <-ticker.C:
			model.observeEpoch(observer.bus.epoch.Load())
			if s.zoom != nil {
				s.zoom.collector.observeEpoch(observer.bus.epoch.Load(), time.Now())
			}
			if err := render(time.Now()); err != nil {
				runErr = err
				return
			}
		}
	}
}

type recordingInputDiagnostics interface {
	inputDiagnostics() (uint64, uint64, uint64, float64)
}
