package main

import (
	"errors"
	"math"
	"sync/atomic"
	"testing"
	"time"
)

type fakeRecordingPreviewBackend struct {
	steps, hides, closes atomic.Int32
	entered              chan struct{}
	release              <-chan struct{}
	boundary             bool
	err                  error
}

func (b *fakeRecordingPreviewBackend) open(PointRect) error { return nil }
func (b *fakeRecordingPreviewBackend) step(recordingPreviewFrame) (bool, error) {
	n := b.steps.Add(1)
	if n == 1 && b.entered != nil {
		close(b.entered)
	}
	if b.release != nil {
		<-b.release
	}
	return b.boundary && n == 1, b.err
}
func (b *fakeRecordingPreviewBackend) hide() error  { b.hides.Add(1); return nil }
func (b *fakeRecordingPreviewBackend) close() error { b.closes.Add(1); return nil }
func previewTestFrame() recordingPreviewFrame {
	p, _ := CompileZoom([]ZoomEvent{{Kind: "down", Time: 0, X: .5, Y: .5}}, 1000, 800, 10)
	return recordingPreviewFrame{View: EvaluateViewport(p, 1), Active: true}
}
func previewWait(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("preview worker did not complete")
	}
}

func TestRecordingPreviewStopDoesNotBlockOnFrame(t *testing.T) {
	release := make(chan struct{})
	b := &fakeRecordingPreviewBackend{entered: make(chan struct{}), release: release}
	var cancelled atomic.Int32
	p := startRecordingPreviewBackend(PointRect{W: 1000, H: 800}, func(time.Time) recordingPreviewFrame { return previewTestFrame() }, func() { cancelled.Add(1) }, nil, b, time.Millisecond)
	previewWait(t, b.entered)
	returned := make(chan struct{})
	go func() { p.Stop(); p.Stop(); close(returned) }()
	previewWait(t, returned)
	select {
	case <-p.Done():
		t.Fatal("worker completed before blocked frame returned")
	default:
	}
	close(release)
	previewWait(t, p.Done())
	if b.closes.Load() != 1 || cancelled.Load() != 1 {
		t.Fatal("owner cleanup/cancel was not performed once")
	}
}
func TestRecordingPreviewBoundarySuspendsUntilIdentity(t *testing.T) {
	b := &fakeRecordingPreviewBackend{boundary: true, entered: make(chan struct{})}
	var active atomic.Bool
	active.Store(true)
	cancelled := make(chan struct{}, 3)
	p := startRecordingPreviewBackend(PointRect{W: 1000, H: 800}, func(time.Time) recordingPreviewFrame { f := previewTestFrame(); f.Active = active.Load(); return f }, func() { cancelled <- struct{}{} }, nil, b, time.Millisecond)
	previewWait(t, cancelled)
	time.Sleep(8 * time.Millisecond)
	if b.steps.Load() != 1 {
		t.Fatal("canceled held viewport was shown again")
	}
	active.Store(false)
	until := time.Now().Add(time.Second)
	for b.hides.Load() < 2 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	active.Store(true)
	until = time.Now().Add(time.Second)
	for b.steps.Load() < 2 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	p.Stop()
	previewWait(t, p.Done())
	if b.steps.Load() < 2 {
		t.Fatal("next physical hold did not resume after identity")
	}
}
func TestRecordingPreviewErrorsRestoreAndReport(t *testing.T) {
	b := &fakeRecordingPreviewBackend{err: errors.New("capture failed")}
	reported := make(chan error, 1)
	p := startRecordingPreviewBackend(PointRect{W: 1000, H: 800}, func(time.Time) recordingPreviewFrame { return previewTestFrame() }, nil, func(e error) { reported <- e }, b, time.Millisecond)
	previewWait(t, p.Done())
	if b.closes.Load() != 1 {
		t.Fatal("failed frame skipped owner cleanup")
	}
	select {
	case e := <-reported:
		if e == nil {
			t.Fatal("nil report")
		}
	default:
		t.Fatal("failure silently lost")
	}
}
func TestRecordingPreviewUsesForwardSourceCoordinates(t *testing.T) {
	r := PointRect{W: 1000, H: 800}
	v := previewTestFrame().View
	if validateRecordingPreviewView(r, v) != nil {
		t.Fatal("shared model rejected")
	}
	// At 2x around the center, source (665,400) presents at (830,400),
	// inside the toolbar; (50,400) presents outside the recording viewport.
	for _, p := range [][2]int32{{50, 400}, {665, 400}} {
		if !recordingPreviewBoundary(r, PointRect{X: 800, Y: 380, W: 100, H: 40}, v, p[0], p[1]) {
			t.Fatal("forward boundary/toolbar failed", p)
		}
	}
	if recordingPreviewBoundary(r, PointRect{}, v, 500, 400) {
		t.Fatal("center falsely canceled")
	}
	bad := v
	bad.SX = math.NaN()
	if validateRecordingPreviewView(r, bad) == nil {
		t.Fatal("invalid viewport accepted")
	}
	bad = v
	bad.X++
	if validateRecordingPreviewView(r, bad) == nil {
		t.Fatal("inconsistent crop accepted")
	}
	r.X = -1200
	r.Y = -400
	if recordingPreviewBoundary(r, PointRect{}, v, -700, 0) {
		t.Fatal("negative physical coordinates rejected")
	}
}

func TestAnnotationF2ViewRoundtripAndToolbarTemporaryHide(t *testing.T) {
	r := PointRect{X: -1200, Y: -400, W: 1000, H: 800}
	v := previewTestFrame().View
	tr := recordingViewTransform{r, v}
	for _, raw := range [][2]float64{{-700, 0}, {-650, -50}, {-800, 40}} {
		vx, vy := tr.visible(raw[0], raw[1])
		sx, sy := tr.source(vx, vy)
		if math.Abs(sx-raw[0]) > 1e-9 || math.Abs(sy-raw[1]) > 1e-9 {
			t.Fatal("source/view conversion drift")
		}
		// A native LL coordinate is already source space. Applying inverse
		// directly to raw would separate the annotation and visible cursor.
		if vx != raw[0] || vy != raw[1] {
			ix, iy := tr.source(raw[0], raw[1])
			if ix == sx && iy == sy {
				t.Fatal("test did not distinguish coordinate provenance")
			}
		}
	}
	bar := PointRect{-750, -20, 100, 40}
	if !recordingPreviewToolbarHit(r, bar, v, -700, 0) {
		t.Fatal("toolbar must temporarily hide preview")
	}
	if recordingPreviewToolbarHit(r, PointRect{}, v, -700, 0) {
		t.Fatal("empty toolbar hit")
	}
	// Leaving the toolbar remains a valid held viewport; the model/time and
	// source endpoints never receive a synthetic cancel from toolbar hiding.
	if validateRecordingPreviewView(r, v) != nil {
		t.Fatal("held view invalidated")
	}
}
func TestRecordingPreviewGuardianKeepsLateHideRecovery(t *testing.T) {
	logFailure := errors.New("fake restore log disk failure")
	finished, reported := recordingPreviewRecoveryFinished(true, true, recordingPreviewRestoreVerified(true, true, 0, 0), logFailure)
	if !finished || !errors.Is(reported, logFailure) {
		t.Fatal("terminal successful restore was kept armed by log failure")
	}
	if done, _ := recordingPreviewRecoveryFinished(true, false, true, logFailure); done {
		t.Fatal("nonterminal late-hide responsibility retired after log failure")
	}
	if done, _ := recordingPreviewRecoveryFinished(true, true, false, logFailure); done {
		t.Fatal("failed actual restoration retired")
	}
	g := recordingPreviewRecovery{}
	restore, exit := g.action(true, false, true, false, 1, 100, 1600)
	if restore || exit {
		t.Fatal("premature recovery")
	}
	restore, exit = g.action(true, false, true, false, 1, 1600, 1600)
	if !restore || exit {
		t.Fatal("guardian retired before late hide")
	}
	restore, exit = g.action(true, false, false, false, 1, 1620, 1600)
	if !restore || exit {
		t.Fatal("late hide lost guardian")
	}
	restore, exit = g.action(false, false, false, false, 1, 1640, 1600)
	if !restore || exit {
		t.Fatal("parent death skipped final restore")
	}
	if !recordingPreviewRestoreVerified(true, true, 0, 0) {
		t.Fatal("source application's hidden cursor prevented Mag retirement")
	}
	if recordingPreviewRestoreVerified(true, false, 1, 1) || recordingPreviewRestoreVerified(false, true, 0, 0) {
		t.Fatal("unverified API/query restoration accepted")
	}
}
