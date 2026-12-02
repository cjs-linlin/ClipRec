package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type recordingSessionPhase uint8

const (
	recordingSessionStarting recordingSessionPhase = iota
	recordingSessionRecording
	recordingSessionPausing
	recordingSessionPaused
	recordingSessionStopping
	recordingSessionCanceling
	recordingSessionComplete
	recordingSessionCanceled
	recordingSessionFailed
)

type recordingPartResult struct {
	duration time.Duration
	err      error
	warning  error
}

// All blocking operations belong to the session worker. stop/cancel may be
// called concurrently with start or wait, and must retain requests made before
// the child exists. They are never called by the native UI/input thread.
type recordingSessionPart interface {
	start() error
	wait() error
	stop()
	cancel()
	finish(time.Time, bool) recordingPartResult
}

// Retired input owners may still own recovery files after a failed post-process.
// Keep their cleanup barrier until the whole session reaches its terminal state.
type recordingSessionResources interface {
	recordingRecoveryRequired() bool
	cleanupRecordingResources(canceled bool) error
}

type recordingSessionOps struct {
	part    func(string) (recordingSessionPart, error)
	join    func(context.Context, []string, string) error
	remove  func(string) error
	changed func()
	ended   func()
	now     func() time.Time
}

type recordingSessionSnapshot struct {
	phase   recordingSessionPhase
	active  recordingSessionPart
	elapsed time.Duration
	err     error
	warning error
}

// The UI owns only the pointer to this session. State and terminal decisions
// share a short lock; no process, probing, storage or owner-join holds it.
type recordingSession struct {
	mu            sync.Mutex
	phase         recordingSessionPhase
	output        string
	parts         []string
	registered    []string
	resources     []recordingSessionResources
	recoveryPaths map[string]bool
	active        recordingSessionPart
	partNumber    int
	completed     time.Duration
	frozen        time.Duration
	activeAt      time.Time
	err, warning  error
	wake          chan struct{}
	done          chan struct{}
	ctx           context.Context
	cancelJoin    context.CancelFunc
	ops           recordingSessionOps
}

func newRecordingSession(output string, ops recordingSessionOps) *recordingSession {
	if ops.now == nil {
		ops.now = time.Now
	}
	if ops.remove == nil {
		ops.remove = os.Remove
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &recordingSession{phase: recordingSessionStarting, output: output,
		registered: []string{output, ZoomSidecarPath(output)}, wake: make(chan struct{}, 1),
		done: make(chan struct{}), ctx: ctx, cancelJoin: cancel, ops: ops}
}

func (s *recordingSession) elapsedLocked(now time.Time) time.Duration {
	if s.phase == recordingSessionRecording && !s.activeAt.IsZero() {
		return s.completed + max(time.Duration(0), now.Sub(s.activeAt))
	}
	return s.frozen
}

func (s *recordingSession) snapshot() recordingSessionSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return recordingSessionSnapshot{s.phase, s.active, s.elapsedLocked(s.ops.now()), s.err, s.warning}
}

func (s *recordingSession) pending() bool {
	select {
	case <-s.done:
		return false
	default:
		return true
	}
}

func (s *recordingSession) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
	if s.ops.changed != nil {
		s.ops.changed()
	}
}

// pause toggles only at stable boundaries. A second click while the previous
// encoder/input/writer is draining cannot start another owner.
func (s *recordingSession) pause() bool {
	s.mu.Lock()
	var part recordingSessionPart
	switch s.phase {
	case recordingSessionStarting, recordingSessionRecording:
		s.frozen = s.elapsedLocked(s.ops.now())
		s.activeAt = time.Time{}
		s.phase, part = recordingSessionPausing, s.active
	case recordingSessionPaused:
		s.phase = recordingSessionStarting
	default:
		s.mu.Unlock()
		return false
	}
	s.mu.Unlock()
	if part != nil {
		go part.stop()
	}
	s.signal()
	return true
}

func (s *recordingSession) stop() bool {
	s.mu.Lock()
	switch s.phase {
	case recordingSessionStopping, recordingSessionCanceling, recordingSessionComplete, recordingSessionCanceled, recordingSessionFailed:
		s.mu.Unlock()
		return false
	}
	s.frozen = s.elapsedLocked(s.ops.now())
	s.activeAt = time.Time{}
	s.phase = recordingSessionStopping
	part := s.active
	s.mu.Unlock()
	if part != nil {
		go part.stop()
	}
	s.signal()
	return true
}

func (s *recordingSession) cancel() bool {
	s.mu.Lock()
	switch s.phase {
	case recordingSessionComplete, recordingSessionCanceled, recordingSessionFailed:
		s.mu.Unlock()
		return false
	}
	s.frozen = s.elapsedLocked(s.ops.now())
	s.activeAt = time.Time{}
	s.phase = recordingSessionCanceling
	part := s.active
	s.mu.Unlock()
	s.cancelJoin()
	if part != nil {
		go part.cancel()
	}
	s.signal()
	return true
}

func (s *recordingSession) nextPartPath() string {
	s.partNumber++
	base := strings.TrimSuffix(filepath.Base(s.output), filepath.Ext(s.output))
	return filepath.Join(filepath.Dir(s.output), fmt.Sprintf(".%s.part-%04d.mp4", base, s.partNumber))
}

func (s *recordingSession) run() {
	defer func() {
		s.cancelJoin()
		close(s.done)
		if s.ops.ended != nil {
			s.ops.ended()
		}
	}()
	for {
		s.mu.Lock()
		phase := s.phase
		if phase == recordingSessionPaused {
			s.mu.Unlock()
			<-s.wake
			continue
		}
		if phase == recordingSessionCanceling {
			s.mu.Unlock()
			s.finishCanceled()
			return
		}
		if phase == recordingSessionStopping {
			s.mu.Unlock()
			s.finishRecording()
			return
		}
		if phase == recordingSessionPausing {
			s.phase = recordingSessionPaused // pause before the first part starts.
			s.mu.Unlock()
			s.signal()
			continue
		}
		path := s.nextPartPath()
		s.mu.Unlock()
		part, err := s.ops.part(path)
		if err != nil {
			s.partFailed(err)
			continue
		}
		s.mu.Lock()
		// A successful factory owns both paths exclusively. A failed O_EXCL
		// reservation must never register a pre-existing file for deletion.
		s.registered = append(s.registered, path, ZoomSidecarPath(path))
		s.active = part
		phase = s.phase
		s.mu.Unlock()
		if phase != recordingSessionStarting {
			// The factory may finish after Pause/Cancel. Its writer still has
			// to retire, but no child is allowed to start after that request.
			part.cancel()
			part.finish(s.ops.now(), true)
			s.partFinished(path, recordingPartResult{}, nil)
			continue
		}
		if err = part.start(); err != nil {
			part.finish(s.ops.now(), true)
			s.partFailed(err)
			continue
		}
		s.mu.Lock()
		phase = s.phase
		if phase == recordingSessionStarting {
			s.phase, s.activeAt, s.frozen = recordingSessionRecording, s.ops.now(), s.completed
		}
		s.mu.Unlock()
		switch phase {
		case recordingSessionPausing, recordingSessionStopping:
			go part.stop()
		case recordingSessionCanceling:
			go part.cancel()
		}
		s.signal()
		waitErr := part.wait()
		at := s.ops.now()
		s.mu.Lock()
		if s.phase == recordingSessionRecording {
			s.frozen = s.elapsedLocked(at)
			s.activeAt, s.phase = time.Time{}, recordingSessionStopping
		}
		canceled := s.phase == recordingSessionCanceling
		s.mu.Unlock()
		s.signal()
		result := part.finish(at, canceled)
		s.partFinished(path, result, waitErr)
	}
}

func (s *recordingSession) partFailed(err error) {
	s.mu.Lock()
	s.active = nil
	if s.phase != recordingSessionCanceling {
		s.err = errors.Join(s.err, err)
		s.phase = recordingSessionStopping
	}
	s.mu.Unlock()
	s.signal()
}

func (s *recordingSession) partFinished(path string, result recordingPartResult, waitErr error) {
	s.mu.Lock()
	if resources, ok := s.active.(recordingSessionResources); ok {
		s.resources = append(s.resources, resources)
		if resources.recordingRecoveryRequired() {
			if s.recoveryPaths == nil {
				s.recoveryPaths = make(map[string]bool)
			}
			s.recoveryPaths[path], s.recoveryPaths[ZoomSidecarPath(path)] = true, true
		}
	}
	s.active = nil // finish has joined input, preview and the sidecar writer.
	if result.err == nil && result.duration > 0 {
		s.parts = append(s.parts, path)
		s.completed += result.duration
	}
	if s.phase != recordingSessionCanceling {
		// q can arrive before the first video frame during a quick pause.
		// Absent calibration and the empty-output encoder exit are expected.
		if !errors.Is(result.err, errRecordingPartEmpty) {
			s.warning = errors.Join(s.warning, result.warning, waitErr, result.err)
		}
		if s.phase == recordingSessionPausing {
			s.phase = recordingSessionPaused
		}
	}
	s.mu.Unlock()
	s.signal()
}

// Only exclusively owned paths registered by this session are eligible for
// deletion. No directory scan, wildcard, recursive removal or shared log is used.
func (s *recordingSession) removeRegistered(includeOutput bool) error {
	var result error
	for _, resources := range s.resources {
		result = errors.Join(result, resources.cleanupRecordingResources(includeOutput))
	}
	for _, path := range s.registered {
		if !includeOutput && (path == s.output || path == ZoomSidecarPath(s.output)) {
			continue
		}
		if !includeOutput && s.recoveryPaths[path] {
			continue
		}
		if err := s.ops.remove(path); err != nil && !os.IsNotExist(err) {
			result = errors.Join(result, fmt.Errorf("清理本次录制文件 %s：%w", filepath.Base(path), err))
		}
	}
	return result
}

func (s *recordingSession) finishCanceled() {
	err := s.removeRegistered(true)
	s.mu.Lock()
	s.phase, s.err = recordingSessionCanceled, err
	s.mu.Unlock()
}

func (s *recordingSession) finishRecording() {
	s.mu.Lock()
	parts := append([]string(nil), s.parts...)
	s.mu.Unlock()
	var err error
	if len(parts) == 0 {
		err = errors.New("录制未生成有效视频")
	} else {
		err = s.ops.join(s.ctx, parts, s.output)
	}
	s.mu.Lock()
	canceled := s.phase == recordingSessionCanceling
	s.mu.Unlock()
	if canceled {
		// join has returned (including CommandContext's Wait) before deletion.
		s.finishCanceled()
		return
	}
	if err == nil {
		cleanupErr := s.removeRegistered(false)
		s.mu.Lock()
		// Cancel can arrive while cleanup runs. It remains the terminal winner.
		canceled = s.phase == recordingSessionCanceling
		if !canceled {
			s.phase, s.frozen = recordingSessionComplete, s.completed
			s.warning = errors.Join(s.warning, s.err, cleanupErr)
			s.err = nil
		}
		s.mu.Unlock()
		if canceled {
			s.finishCanceled()
		}
		return
	}
	s.mu.Lock()
	canceled = s.phase == recordingSessionCanceling
	if !canceled {
		s.phase, s.err = recordingSessionFailed, errors.Join(s.err, err)
	}
	s.mu.Unlock()
	if canceled {
		s.finishCanceled()
	}
}
