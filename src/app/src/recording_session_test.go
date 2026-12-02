package main

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeRecordingPart struct {
	startEntered, startGate   chan struct{}
	finishEntered, finishGate chan struct{}
	exit                      chan struct{}
	exitOnce                  sync.Once
	starts, stops, kills      atomic.Int32
	duration                  time.Duration
	finishErr, finishWarning  error
	waitErr                   error
}

func fakeSessionPart(duration time.Duration) *fakeRecordingPart {
	p := &fakeRecordingPart{startEntered: make(chan struct{}), startGate: make(chan struct{}),
		finishEntered: make(chan struct{}), finishGate: make(chan struct{}), exit: make(chan struct{}), duration: duration}
	close(p.startGate)
	close(p.finishGate)
	return p
}

func (p *fakeRecordingPart) start() error {
	p.starts.Add(1)
	close(p.startEntered)
	<-p.startGate
	return nil
}
func (p *fakeRecordingPart) wait() error { <-p.exit; return p.waitErr }
func (p *fakeRecordingPart) stop() {
	p.stops.Add(1)
	p.exitOnce.Do(func() { close(p.exit) })
}
func (p *fakeRecordingPart) cancel() {
	p.kills.Add(1)
	p.exitOnce.Do(func() { close(p.exit) })
}
func (p *fakeRecordingPart) finish(_ time.Time, canceled bool) recordingPartResult {
	close(p.finishEntered)
	<-p.finishGate
	if canceled {
		return recordingPartResult{}
	}
	return recordingPartResult{duration: p.duration, err: p.finishErr, warning: p.finishWarning}
}

type fakeSessionClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *fakeSessionClock) now() time.Time          { c.mu.Lock(); defer c.mu.Unlock(); return c.at }
func (c *fakeSessionClock) advance(d time.Duration) { c.mu.Lock(); c.at = c.at.Add(d); c.mu.Unlock() }

func awaitSessionPhase(t *testing.T, s *recordingSession, want recordingSessionPhase) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if s.snapshot().phase == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("phase=%v want %v", s.snapshot().phase, want)
}

func awaitSessionDone(t *testing.T, s *recordingSession) {
	t.Helper()
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
		t.Fatal("session did not retire")
	}
}

func TestRecordingSessionPauseFreezesClockAndWaitsForOwners(t *testing.T) {
	clock := &fakeSessionClock{at: time.Unix(1700000000, 0)}
	first, second := fakeSessionPart(2*time.Second), fakeSessionPart(3*time.Second)
	first.finishGate = make(chan struct{})
	var factory atomic.Int32
	var joined, removed []string
	output := filepath.Join(t.TempDir(), "recording-session.mp4")
	s := newRecordingSession(output, recordingSessionOps{
		part: func(string) (recordingSessionPart, error) {
			if factory.Add(1) == 1 {
				return first, nil
			}
			return second, nil
		},
		join: func(_ context.Context, parts []string, out string) error {
			if out != output {
				t.Errorf("changed final recording name: %s", out)
			}
			joined = append(joined, parts...)
			return nil
		},
		remove: func(path string) error { removed = append(removed, path); return nil }, now: clock.now,
	})
	go s.run()
	awaitSessionPhase(t, s, recordingSessionRecording)
	clock.advance(1500 * time.Millisecond)
	if !s.pause() {
		t.Fatal("pause rejected")
	}
	<-first.finishEntered
	clock.advance(30 * time.Second)
	if got := s.snapshot().elapsed; got != 1500*time.Millisecond {
		t.Fatalf("paused clock moved: %v", got)
	}
	if s.pause() || factory.Load() != 1 {
		t.Fatal("continued before the old input/writer retired")
	}
	close(first.finishGate)
	awaitSessionPhase(t, s, recordingSessionPaused)
	if got := s.snapshot().elapsed; got != 1500*time.Millisecond {
		t.Fatalf("draining changed frozen clock: %v", got)
	}
	if !s.pause() {
		t.Fatal("continue rejected")
	}
	<-second.startEntered
	awaitSessionPhase(t, s, recordingSessionRecording)
	if got := s.snapshot().elapsed; got != 2*time.Second {
		t.Fatalf("resume did not use calibrated media duration: %v", got)
	}
	clock.advance(time.Second)
	if !s.stop() {
		t.Fatal("stop rejected")
	}
	awaitSessionDone(t, s)
	if got := s.snapshot(); got.phase != recordingSessionComplete || got.elapsed != 5*time.Second {
		t.Fatalf("result=%+v", got)
	}
	if len(joined) != 2 || filepath.Base(joined[0]) != ".recording-session.part-0001.mp4" || filepath.Base(joined[1]) != ".recording-session.part-0002.mp4" {
		t.Fatalf("parts=%v", joined)
	}
	if len(removed) != 4 {
		t.Fatalf("successful join removed wrong paths: %v", removed)
	}
	for _, path := range removed {
		if path == output || path == ZoomSidecarPath(output) {
			t.Fatal("deleted final output")
		}
	}
}

func TestRecordingSessionCancelWinsLateStartAndWaitsForWriter(t *testing.T) {
	p := fakeSessionPart(time.Second)
	p.startGate, p.finishGate = make(chan struct{}), make(chan struct{})
	var removed atomic.Int32
	var joined atomic.Bool
	s := newRecordingSession(filepath.Join(t.TempDir(), "cancel.mp4"), recordingSessionOps{
		part:   func(string) (recordingSessionPart, error) { return p, nil },
		join:   func(context.Context, []string, string) error { joined.Store(true); return nil },
		remove: func(string) error { removed.Add(1); return nil },
	})
	go s.run()
	<-p.startEntered
	if !s.cancel() {
		t.Fatal("cancel rejected")
	}
	if !s.pending() || removed.Load() != 0 {
		t.Fatal("cleanup raced the starting encoder")
	}
	close(p.startGate)
	<-p.finishEntered
	if got := s.snapshot().phase; got != recordingSessionCanceling {
		t.Fatalf("late Start resurrected capture: %v", got)
	}
	if removed.Load() != 0 {
		t.Fatal("deleted events before writer finished")
	}
	close(p.finishGate)
	awaitSessionDone(t, s)
	if s.snapshot().phase != recordingSessionCanceled || joined.Load() || removed.Load() != 4 || p.kills.Load() == 0 {
		t.Fatal("canceled session was not fully discarded")
	}
}

func TestRecordingSessionCancelStopsJoinBeforeDeletingOutput(t *testing.T) {
	p := fakeSessionPart(time.Second)
	joinEntered, joinSawCancel, joinRelease := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var removed atomic.Int32
	s := newRecordingSession(filepath.Join(t.TempDir(), "cancel-join.mp4"), recordingSessionOps{
		part: func(string) (recordingSessionPart, error) { return p, nil },
		join: func(ctx context.Context, _ []string, _ string) error {
			close(joinEntered)
			<-ctx.Done()
			close(joinSawCancel)
			<-joinRelease
			return ctx.Err()
		},
		remove: func(string) error { removed.Add(1); return nil },
	})
	go s.run()
	awaitSessionPhase(t, s, recordingSessionRecording)
	s.stop()
	<-joinEntered
	s.cancel()
	<-joinSawCancel
	if removed.Load() != 0 || !s.pending() {
		t.Fatal("cleanup raced the join process Wait")
	}
	close(joinRelease)
	awaitSessionDone(t, s)
	if s.snapshot().phase != recordingSessionCanceled || removed.Load() != 4 {
		t.Fatal("join cancellation did not discard final files")
	}
}

func TestRecordingSessionCancelBeforeFactoryCannotLaunchEncoder(t *testing.T) {
	p := fakeSessionPart(time.Second)
	factoryEntered, factoryRelease := make(chan struct{}), make(chan struct{})
	var removed atomic.Int32
	s := newRecordingSession(filepath.Join(t.TempDir(), "cancel-factory.mp4"), recordingSessionOps{
		part:   func(string) (recordingSessionPart, error) { close(factoryEntered); <-factoryRelease; return p, nil },
		remove: func(string) error { removed.Add(1); return nil },
	})
	go s.run()
	<-factoryEntered
	s.cancel()
	close(factoryRelease)
	awaitSessionDone(t, s)
	if p.starts.Load() != 0 || removed.Load() != 4 || s.snapshot().phase != recordingSessionCanceled {
		t.Fatal("late factory launched or leaked a canceled part")
	}
}

func TestRecordingSessionPausedStopDoesNotStartAnotherPart(t *testing.T) {
	p := fakeSessionPart(time.Second)
	var count, joined atomic.Int32
	s := newRecordingSession(filepath.Join(t.TempDir(), "paused-stop.mp4"), recordingSessionOps{
		part:   func(string) (recordingSessionPart, error) { count.Add(1); return p, nil },
		join:   func(_ context.Context, parts []string, _ string) error { joined.Store(int32(len(parts))); return nil },
		remove: func(string) error { return nil },
	})
	go s.run()
	awaitSessionPhase(t, s, recordingSessionRecording)
	s.pause()
	awaitSessionPhase(t, s, recordingSessionPaused)
	s.stop()
	awaitSessionDone(t, s)
	if count.Load() != 1 || joined.Load() != 1 || s.snapshot().phase != recordingSessionComplete {
		t.Fatal("paused Stop recorded another segment")
	}
}

func TestRecordingSessionFailedReservationNeverDeletesCollidingPath(t *testing.T) {
	factoryEntered, factoryRelease := make(chan struct{}), make(chan struct{})
	var removed []string
	output := filepath.Join(t.TempDir(), "collision.mp4")
	s := newRecordingSession(output, recordingSessionOps{
		part: func(string) (recordingSessionPart, error) {
			close(factoryEntered)
			<-factoryRelease
			return nil, errors.New("already exists")
		},
		remove: func(path string) error { removed = append(removed, path); return nil },
	})
	go s.run()
	<-factoryEntered
	s.cancel()
	close(factoryRelease)
	awaitSessionDone(t, s)
	if len(removed) != 2 || removed[0] != output || removed[1] != ZoomSidecarPath(output) {
		t.Fatalf("collision was registered for deletion: %v", removed)
	}
}

func TestRecordingSessionCancelDuringSuccessfulCleanupStillDiscardsOutput(t *testing.T) {
	p := fakeSessionPart(time.Second)
	cleanupEntered, cleanupRelease := make(chan struct{}), make(chan struct{})
	var cleanupOnce sync.Once
	var removed []string
	output := filepath.Join(t.TempDir(), "cancel-cleanup.mp4")
	s := newRecordingSession(output, recordingSessionOps{
		part: func(string) (recordingSessionPart, error) { return p, nil },
		join: func(context.Context, []string, string) error { return nil },
		remove: func(path string) error {
			cleanupOnce.Do(func() { close(cleanupEntered); <-cleanupRelease })
			removed = append(removed, path)
			return nil
		},
	})
	go s.run()
	awaitSessionPhase(t, s, recordingSessionRecording)
	s.stop()
	<-cleanupEntered
	s.cancel()
	close(cleanupRelease)
	awaitSessionDone(t, s)
	if s.snapshot().phase != recordingSessionCanceled {
		t.Fatal("successful cleanup overwrote cancellation")
	}
	for _, path := range []string{output, ZoomSidecarPath(output)} {
		found := false
		for _, removedPath := range removed {
			found = found || removedPath == path
		}
		if !found {
			t.Fatalf("cancellation left final output %s", path)
		}
	}
}

func TestRecordingSessionQuickPauseIgnoresEmptyPartWarnings(t *testing.T) {
	for _, continueRecording := range []bool{false, true} {
		t.Run(map[bool]string{false: "only-empty", true: "empty-then-valid"}[continueRecording], func(t *testing.T) {
			empty, valid := fakeSessionPart(0), fakeSessionPart(time.Second)
			empty.finishErr, empty.finishWarning = errRecordingPartEmpty, errors.New("empty calibration")
			empty.waitErr = errors.New("encoder produced no frames")
			var count, joins atomic.Int32
			s := newRecordingSession(filepath.Join(t.TempDir(), "quick-pause.mp4"), recordingSessionOps{
				part: func(string) (recordingSessionPart, error) {
					if count.Add(1) == 1 {
						return empty, nil
					}
					return valid, nil
				},
				join: func(_ context.Context, parts []string, _ string) error {
					joins.Store(int32(len(parts)))
					return nil
				},
				remove: func(string) error { return nil },
			})
			go s.run()
			awaitSessionPhase(t, s, recordingSessionRecording)
			s.pause()
			awaitSessionPhase(t, s, recordingSessionPaused)
			if s.snapshot().warning != nil {
				t.Fatal("empty pause produced a warning")
			}
			if continueRecording {
				s.pause()
				<-valid.startEntered
				awaitSessionPhase(t, s, recordingSessionRecording)
			}
			s.stop()
			awaitSessionDone(t, s)
			if s.snapshot().warning != nil {
				t.Fatal("empty output warning leaked into final recording")
			}
			if continueRecording {
				if joins.Load() != 1 || s.snapshot().phase != recordingSessionComplete {
					t.Fatal("valid resumed part was not kept")
				}
			} else if joins.Load() != 0 || s.snapshot().phase != recordingSessionFailed || s.snapshot().err == nil {
				t.Fatal("all-empty Stop did not report missing video")
			}
		})
	}
}
