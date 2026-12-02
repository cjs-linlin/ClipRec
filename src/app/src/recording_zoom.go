package main

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Only the F2 consumer touches the model; no hook or UI thread writes a file.
// Raw event times retain Go's monotonic reading until the actual MP4 has been
// finalized and its first presentation timestamp has been checked.
type recordingZoomRawEvent struct {
	kind string
	at   time.Time
	x, y float64
}

type recordingZoomCollector struct {
	mu              sync.Mutex
	base            time.Time
	region          PointRect
	raw             []recordingZoomRawEvent
	held            bool
	keyDown         bool
	stopped         bool
	epoch           uint64
	warning         string
	clockReason     string
	integrityReason string
	interrupted     bool
	onChange        func([]recordingZoomRawEvent, string)
	liveProgram     *ZoomProgram
	liveCount       int
}

// The live layer uses the same source-time curve as preview/export. A large
// horizon only extends the final held state; it does not synthesize an up.
func (c *recordingZoomCollector) previewFrame(now time.Time) recordingPreviewFrame {
	c.mu.Lock()
	defer c.mu.Unlock()
	frame := recordingPreviewFrame{View: ZoomViewport{Width: c.region.W, Height: c.region.H, SX: 1, SY: 1}}
	if c.stopped || c.integrityReason != "" || c.clockReason != "" || len(c.raw) == 0 {
		return frame
	}
	seconds := math.Max(0, now.Sub(c.base).Seconds())
	if c.liveProgram == nil || c.liveCount != len(c.raw) || c.liveProgram.Duration < seconds+1 {
		events := make([]ZoomEvent, 0, len(c.raw))
		for _, event := range c.raw {
			events = append(events, ZoomEvent{Kind: event.kind, Time: math.Max(0, event.at.Sub(c.base).Seconds()), X: event.x, Y: event.y})
		}
		program, err := CompileZoom(events, c.region.W, c.region.H, seconds+3600)
		if err != nil {
			return frame
		}
		c.liveProgram, c.liveCount = &program, len(c.raw)
	}
	frame.View = EvaluateViewport(*c.liveProgram, seconds)
	frame.Active = frame.View.SX > 1+DefaultZoomSpec().Epsilon
	return frame
}

func (c *recordingZoomCollector) cancelPreview(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped || !c.held {
		return
	}
	c.cancelLocked(now)
	c.keyDown = true // a physical release is required before a fresh press.
	c.changedLocked()
}

func (c *recordingZoomCollector) previewFailed(err error) {
	if err == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.warnLocked("实时放大预览已停止，原画录制及后期处理保留：" + err.Error())
	if !c.stopped {
		c.changedLocked()
	}
}

func (c *recordingZoomCollector) warnLocked(reason string) {
	c.interrupted = true
	if reason != "" && !strings.Contains(c.warning, reason) && len(c.warning) < 1500 {
		if c.warning != "" {
			c.warning += "; "
		}
		c.warning += reason
	}
}

func (c *recordingZoomCollector) sampleLocked(now time.Time) {
	drift := time.Duration(now.UnixNano()-c.base.UnixNano()) - now.Sub(c.base)
	if drift < 0 {
		drift = -drift
	}
	if drift > 5*time.Millisecond {
		c.clockReason = "wall clock changed relative to monotonic time"
	}
}

func (c *recordingZoomCollector) changedLocked() {
	if c.onChange != nil {
		c.onChange(append([]recordingZoomRawEvent(nil), c.raw...), c.warning)
	}
}

func (c *recordingZoomCollector) appendLocked(kind string, at time.Time, x, y float64) {
	if at.Before(c.base) {
		at = c.base
	}
	if n := len(c.raw); n > 0 && at.Before(c.raw[n-1].at) {
		// A regressing native timestamp must never create an invalid sidecar.
		c.clockReason = "F2 event timestamps regressed"
		at = c.raw[n-1].at
	}
	c.raw = append(c.raw, recordingZoomRawEvent{kind: kind, at: at, x: x, y: y})
}

func (c *recordingZoomCollector) cancelLocked(now time.Time) {
	if c.held {
		c.appendLocked("cancel", now, 0, 0)
		c.held = false
	}
}

func (c *recordingZoomCollector) observeEpoch(epoch uint64, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sampleLocked(now)
	if epoch != c.epoch {
		c.epoch = epoch
		if !c.stopped {
			c.cancelLocked(now)
		}
		// Even a lost first down leaves key state unknown. Require a physical
		// up before accepting any new down/autorepeat.
		c.keyDown = true
		c.warnLocked("input events were lost or suppressed; held zoom cancelled")
		c.integrityReason = "input events were lost or suppressed"
		if !c.stopped {
			c.changedLocked()
		}
	}
}

// Returns true for every F2 message, including a filtered one. F2 must never
// enter recordingClickModel.input, which would reset a pending double click.
func (c *recordingZoomCollector) input(event recordingInputEvent, policy recordingClickPolicy, now time.Time) bool {
	if event.Kind != "f2-down" && event.Kind != "f2-up" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped {
		return true
	}
	c.sampleLocked(now)
	if event.Epoch != c.epoch {
		return true
	}
	// LLKHF_INJECTED is 0x10; mouse injection has a different flag.
	if event.Flags&0x10 != 0 {
		return true
	}
	if !event.DelayValid || event.Received.IsZero() || now.Before(event.Received) {
		c.cancelLocked(now)
		c.clockReason = "F2 native timestamp could not be mapped"
		c.warnLocked(c.clockReason)
		c.changedLocked()
		return true
	}
	at := event.Received.Add(-time.Duration(event.DelayMillis) * time.Millisecond)
	if event.Kind == "f2-up" {
		c.keyDown = false
		if c.held {
			c.appendLocked("up", at, 0, 0)
			c.held = false
			c.changedLocked()
		}
		return true
	}
	if c.keyDown {
		return true
	}
	c.keyDown = true
	point, inside := normalizeRecordingPoint(c.region, event.X, event.Y)
	if !event.HasPoint || !inside || containsPhysicalPoint(policy.Toolbar, event.X, event.Y) {
		return true
	}
	// Reserve one slot for a stop/cancel, so a full document is still valid.
	if len(c.raw) >= DefaultZoomSpec().MaxEvents-1 {
		c.cancelLocked(now)
		c.warnLocked("F2 event limit reached; zoom collection stopped")
		c.integrityReason = "F2 event limit reached"
		c.stopped = true
		c.changedLocked()
		return true
	}
	c.appendLocked("down", at, point.U, point.V)
	c.held = true
	c.changedLocked()
	return true
}

func (c *recordingZoomCollector) stop(now time.Time, reason string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sampleLocked(now)
	if reason != "" {
		c.warnLocked(reason)
		c.integrityReason = reason
	}
	if !c.stopped {
		c.cancelLocked(now)
		c.stopped, c.keyDown = true, false
		c.changedLocked()
	}
}

// A single worker replaces the latest checkpoint. The producer only takes a
// short memory lock; blocked storage cannot block a hook, renderer, or UI pump.
type recordingZoomWriter struct {
	mu     sync.Mutex
	latest *ZoomSidecar
	wake   chan struct{}
	final  chan ZoomSidecar
	done   chan struct{}
	write  func(ZoomSidecar) error
	err    error
}

func newRecordingZoomWriter(write func(ZoomSidecar) error) *recordingZoomWriter {
	w := &recordingZoomWriter{wake: make(chan struct{}, 1), final: make(chan ZoomSidecar, 1), done: make(chan struct{}), write: write}
	go func() {
		defer close(w.done)
		for {
			select {
			case doc := <-w.final:
				w.err = w.write(doc)
				return
			case <-w.wake:
				w.mu.Lock()
				doc := w.latest
				w.latest = nil
				w.mu.Unlock()
				if doc != nil {
					_ = w.write(*doc)
				}
			}
		}
	}()
	return w
}

func (w *recordingZoomWriter) checkpoint(doc ZoomSidecar) {
	w.mu.Lock()
	w.latest = &doc
	w.mu.Unlock()
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// Called only by the background capture waiter after collection has stopped.
func (w *recordingZoomWriter) finish(doc ZoomSidecar) error {
	w.final <- doc
	<-w.done
	return w.err
}

// FFmpeg keeps writing debug_ts for the recording lifetime. Always consume it,
// but retain only first-frame integer evidence plus a bounded non-debug tail.
type recordingZoomLog struct {
	mu                               sync.Mutex
	line                             []byte
	discarding                       bool
	inputSeen, encoderSeen           bool
	inputOK, encoderOK               bool
	input, encoder                   recordingPacketPTS
	firstInputLine, firstEncoderLine string
	tail                             []byte
	overlong                         bool
}

const recordingZoomLogTail = 16384
const recordingZoomLogLine = 65536

func (l *recordingZoomLog) lineLocked(line string) {
	if !l.inputSeen && strings.Contains(line, "] demuxer -> ist_index:0:0 type:video ") {
		l.inputSeen = true
		l.firstInputLine = line
		l.input, l.inputOK = firstRecordingVideoPTS(line, 1000000)
	}
	if !l.encoderSeen && strings.Contains(line, "[vost#0:0/") && strings.Contains(line, " encoder <- type:video ") {
		l.encoderSeen = true
		l.firstEncoderLine = line
		l.encoder, l.encoderOK = firstRecordingEncoderPTS(line)
	}
	if strings.Contains(line, " -> ") || strings.Contains(line, " <- ") || strings.Contains(line, "off_time:") {
		return
	}
	l.tail = append(l.tail, line...)
	l.tail = append(l.tail, '\n')
	if len(l.tail) > recordingZoomLogTail {
		l.tail = append([]byte(nil), l.tail[len(l.tail)-recordingZoomLogTail:]...)
	}
}

func (l *recordingZoomLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	count := len(p)
	for len(p) > 0 {
		end := bytes.IndexByte(p, '\n')
		piece := p
		if end >= 0 {
			piece = p[:end]
		}
		if !l.discarding {
			if len(l.line)+len(piece) > recordingZoomLogLine {
				l.line = nil
				l.discarding = true
				l.overlong = true // Never replace a discarded first candidate.
			} else {
				l.line = append(l.line, piece...)
			}
		}
		if end < 0 {
			break
		}
		if !l.discarding {
			l.lineLocked(strings.TrimSuffix(string(l.line), "\r"))
		}
		l.line, l.discarding = l.line[:0], false
		p = p[end+1:]
	}
	return count, nil
}

func (l *recordingZoomLog) clock(base time.Time, firstOutput float64) *recordingClock {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.line) > 0 && !l.discarding {
		l.lineLocked(string(l.line))
		l.line = nil
	}
	c := newRecordingClock(base, l.input, l.encoder, firstOutput)
	if !l.inputSeen || !l.encoderSeen || !l.inputOK || !l.encoderOK {
		c.reason = "missing or unsupported first input/encoder timestamp"
	}
	if l.overlong {
		c.reason = "oversized FFmpeg diagnostic line; first-frame evidence is incomplete"
	}
	return c
}

func (l *recordingZoomLog) bytes() []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	return []byte(l.firstInputLine + "\n" + l.firstEncoderLine + "\n# bounded FFmpeg diagnostic tail\n" + string(l.tail))
}

type recordingZoomCapture struct {
	collector    recordingZoomCollector
	stderr       recordingZoomLog
	writer       *recordingZoomWriter
	video        string
	done         chan struct{}
	finalOnce    sync.Once
	finalErr     error
	inputBus     atomic.Pointer[recordingInputBus]
	sessionMu    sync.Mutex
	session      *recordingClickSession
	inputClosed  bool
	inputOnce    sync.Once
	warningShown bool  // Native UI thread only, after receiving done.
	previewErr   error // protected by sessionMu; does not invalidate clean source/events.
}

func (z *recordingZoomCapture) previewFailed(err error) {
	if err == nil {
		return
	}
	z.sessionMu.Lock()
	if z.previewErr == nil {
		z.previewErr = err
	}
	z.sessionMu.Unlock()
	z.collector.previewFailed(err)
}

func (z *recordingZoomCapture) previewError() error {
	z.sessionMu.Lock()
	defer z.sessionMu.Unlock()
	return z.previewErr
}

// Binding and the stop barrier share a lock: an already-ended encoder can
// never be followed by a late WM_CAPTURE_STARTED installing fresh hooks.
func (z *recordingZoomCapture) bindSession(s *recordingClickSession) bool {
	z.sessionMu.Lock()
	defer z.sessionMu.Unlock()
	z.collector.mu.Lock()
	stopped := z.collector.stopped
	z.collector.mu.Unlock()
	if z.inputClosed || stopped || z.session != nil {
		return false
	}
	z.session = s
	return true
}

// Background capture waiter only. Native UI keeps pumping while both the
// renderer owner and its independent input owner actually release ownership.
func (z *recordingZoomCapture) finishInput(now time.Time) {
	z.inputOnce.Do(func() {
		z.sessionMu.Lock()
		z.inputClosed = true
		s := z.session
		z.sessionMu.Unlock()
		z.sealInput(now)
		if s != nil {
			s.requestStop()
			<-s.done
			z.collector.mu.Lock()
			if s.result.QueueDropped > 0 {
				z.collector.integrityReason = "input queue dropped events"
				z.collector.warnLocked(z.collector.integrityReason)
			}
			if s.result.Error != "" {
				z.collector.integrityReason = "input feedback owner failed: " + s.result.Error
				z.collector.warnLocked(z.collector.integrityReason)
			}
			z.collector.mu.Unlock()
		}
		z.sealInput(now) // Final epoch may arrive during native chain cleanup.
	})
}

func (z *recordingZoomCapture) sealInput(now time.Time) {
	if bus := z.inputBus.Load(); bus != nil {
		z.collector.observeEpoch(bus.epoch.Load(), now)
	}
	z.collector.stop(now, "")
}

func newRecordingZoomCapture(video string, region PointRect, base time.Time) *recordingZoomCapture {
	z := &recordingZoomCapture{video: video, done: make(chan struct{})}
	z.collector.base, z.collector.region = base, region
	z.writer = newRecordingZoomWriter(func(doc ZoomSidecar) error { return WriteZoomSidecar(video, doc) })
	z.collector.onChange = func(raw []recordingZoomRawEvent, warning string) {
		doc := z.checkpoint(raw, warning)
		z.writer.checkpoint(doc)
	}
	z.writer.checkpoint(z.checkpoint(nil, ""))
	return z
}

func (z *recordingZoomCapture) checkpoint(raw []recordingZoomRawEvent, warning string) ZoomSidecar {
	events := make([]ZoomEvent, 0, len(raw))
	for _, event := range raw {
		events = append(events, ZoomEvent{Kind: event.kind, Time: math.Max(0, event.at.Sub(z.collector.base).Seconds()), X: event.x, Y: event.y})
	}
	return ZoomSidecar{Version: ZoomSidecarVersion, Spec: DefaultZoomSpec(),
		Source: ZoomSource{Name: filepath.Base(z.video), Width: z.collector.region.W, Height: z.collector.region.H},
		State:  "recording", ClockTrusted: false, Warning: "录制尚未完成首帧校准；" + warning, Events: events}
}

func (z *recordingZoomCapture) finalizedDocument(source ZoomSource, probeErr error, interrupted bool) ZoomSidecar {
	z.collector.mu.Lock()
	raw := append([]recordingZoomRawEvent(nil), z.collector.raw...)
	warning, clockReason := z.collector.warning, z.collector.clockReason
	integrityReason := z.collector.integrityReason
	interrupted = interrupted || z.collector.interrupted
	z.collector.mu.Unlock()
	doc := z.checkpoint(raw, warning)
	doc.State = "disabled"
	if probeErr != nil {
		doc.Warning = "放大效果已停用：视频首帧校准未完成：" + probeErr.Error()
		return doc
	}
	doc.Source = source
	clock := z.stderr.clock(z.collector.base, source.FirstPTS)
	if math.Abs(source.FirstPTS) > DefaultZoomSpec().Epsilon {
		clock.reason = "non-zero first output PTS is unsupported for source-relative zoom"
	}
	if source.Width != z.collector.region.W || source.Height != z.collector.region.H {
		clock.reason = "recorded physical dimensions differ from selection"
	}
	if clockReason != "" {
		clock.reason = clockReason
	}
	if integrityReason != "" {
		clock.reason = integrityReason
	}
	if clock.reason != "" {
		doc.Warning = "放大效果已停用：" + clock.reason
		return doc
	}
	events := make([]ZoomEvent, 0, len(raw)+1)
	held := false
	for _, event := range raw {
		seconds, err := clock.seconds(recordingInputEvent{Received: event.at, DelayValid: true})
		if err != nil {
			doc.Warning = "放大效果已停用：" + err.Error()
			return doc
		}
		if seconds > source.Duration {
			break
		}
		events = append(events, ZoomEvent{Kind: event.kind, Time: seconds, X: event.x, Y: event.y})
		held = event.kind == "down"
	}
	if held {
		events = append(events, ZoomEvent{Kind: "cancel", Time: source.Duration})
	}
	doc.State, doc.ClockTrusted, doc.Events, doc.Warning = "complete", true, events, warning
	if interrupted {
		doc.State = "interrupted"
	}
	return doc
}

// May wait for probing/storage, but must never be called by the native UI or
// input owner. done closes only after the final sidecar has replaced checkpoints.
func (z *recordingZoomCapture) finalize(probe string, now time.Time, interrupted bool, valid bool) error {
	return z.finalizeWithSource(probe, now, interrupted, valid, nil)
}

// The session has already decoded/probed the finalized part. Reuse that exact
// immutable identity instead of starting another decoder just for the sidecar.
func (z *recordingZoomCapture) finalizeWithSource(probe string, now time.Time, interrupted bool, valid bool, known *ZoomSource) error {
	z.finalOnce.Do(func() {
		defer close(z.done)
		z.finishInput(now)
		var source ZoomSource
		var err error
		if valid {
			if known != nil {
				source = *known
			} else {
				source, err = probeZoomSource(probe, z.video)
			}
		} else {
			err = errors.New("录制未生成有效视频")
		}
		doc := z.finalizedDocument(source, err, interrupted)
		if e := os.WriteFile(filepath.Join(filepath.Dir(z.video), "last-recording.log"), z.stderr.bytes(), 0600); e != nil {
			log.Printf("recording zoom diagnostic log: %v", e)
		}
		z.finalErr = errors.Join(err, z.writer.finish(doc))
		if !doc.ClockTrusted {
			z.finalErr = errors.Join(z.finalErr, fmt.Errorf("%s", doc.Warning))
		}
	})
	return z.finalErr
}
