package main

import (
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"time"
)

func zoomTestCollector() *recordingZoomCollector {
	return &recordingZoomCollector{base: time.Unix(1700000000, 0), region: PointRect{-200, -100, 800, 600}}
}
func zoomTestEvent(c *recordingZoomCollector, kind string, at float64, x, y int32) recordingInputEvent {
	return recordingInputEvent{Kind: kind, Received: c.base.Add(time.Duration(at * float64(time.Second))), DelayValid: true, HasPoint: true, X: x, Y: y}
}
func zoomTestSend(c *recordingZoomCollector, e recordingInputEvent) {
	c.input(e, recordingClickPolicy{Region: c.region}, e.Received)
}

func TestRecordingLivePreviewMatchesSharedCurveAndRelease(t *testing.T) {
	c := zoomTestCollector()
	zoomTestSend(c, zoomTestEvent(c, "f2-down", 1, 0, 0))
	zoomTestSend(c, zoomTestEvent(c, "f2-up", 3, 0, 0))
	p, err := CompileZoom([]ZoomEvent{{Kind: "down", Time: 1, X: .25, Y: 1.0 / 6}, {Kind: "up", Time: 3}}, 800, 600, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, seconds := range []float64{0, 1, 1.05, 1.125, 1.25, 2.9, 3.05, 3.125, 3.25, 4} {
		frame := c.previewFrame(c.base.Add(time.Duration(seconds * float64(time.Second))))
		want := EvaluateViewport(p, seconds)
		if frame.View != want || frame.Active != (want.SX > 1+DefaultZoomSpec().Epsilon) {
			t.Fatalf("live/export curves differ at %.3f: %+v want %+v", seconds, frame, want)
		}
	}
	if !c.previewFrame(c.base.Add(3125 * time.Millisecond)).Active {
		t.Fatal("release animation cut off")
	}
	c.stop(c.base.Add(4*time.Second), "")
	if c.previewFrame(c.base.Add(4 * time.Second)).Active {
		t.Fatal("stopped layer stayed visible")
	}
}

func TestRecordingLiveTwoTimesPreservesPhysicalAnchorAndRestores(t *testing.T) {
	if DefaultZoomSpec().Scale != 2 || DefaultZoomSpec().TransitionSeconds != .25 {
		t.Fatal("new recordings must use 2x with 250ms easing")
	}
	for _, x := range []int32{-200, 200, 599} {
		for _, y := range []int32{-100, 200, 499} {
			c := zoomTestCollector()
			zoomTestSend(c, zoomTestEvent(c, "f2-down", 1, x, y))
			frame := c.previewFrame(c.base.Add(2 * time.Second))
			v := frame.View
			if !frame.Active || v.SX != 2 || v.SY != 2 || v.Width != 1600 || v.Height != 1200 {
				t.Fatalf("weak peak zoom: %+v", frame)
			}
			// Forward the source-space pointer through the presented crop. At
			// peak 2x it must remain at the exact same physical screen pixel.
			px := float64(c.region.X) + (float64(x)-float64(c.region.X))*v.SX - float64(v.X)
			py := float64(c.region.Y) + (float64(y)-float64(c.region.Y))*v.SY - float64(v.Y)
			if px != float64(x) || py != float64(y) {
				t.Fatalf("anchor moved: %g,%g vs %d,%d", px, py, x, y)
			}
			zoomTestSend(c, zoomTestEvent(c, "f2-up", 3, x, y))
			restored := c.previewFrame(c.base.Add(3250 * time.Millisecond))
			if restored.Active || restored.View.SX != 1 || restored.View.SY != 1 || restored.View.X != 0 || restored.View.Y != 0 {
				t.Fatal("release did not restore the original viewport")
			}
		}
	}
}

func TestRecordingLivePreviewLongHoldAndBoundaryCancel(t *testing.T) {
	c := zoomTestCollector()
	zoomTestSend(c, zoomTestEvent(c, "f2-down", 1, 0, 0))
	if !c.previewFrame(c.base.Add(2*time.Second)).Active || !c.previewFrame(c.base.Add(2*time.Hour)).Active {
		t.Fatal("live horizon invented an early release")
	}
	c.cancelPreview(c.base.Add(2*time.Hour + time.Second))
	if c.held || len(c.raw) != 2 || c.raw[1].kind != "cancel" || c.integrityReason != "" {
		t.Fatal("boundary cancellation corrupted source events")
	}
	zoomTestSend(c, zoomTestEvent(c, "f2-down", 7202, 0, 0))
	if len(c.raw) != 2 {
		t.Fatal("boundary autorepeat restarted zoom")
	}
	zoomTestSend(c, zoomTestEvent(c, "f2-up", 7203, 0, 0))
	zoomTestSend(c, zoomTestEvent(c, "f2-down", 7204, 0, 0))
	if !c.held || len(c.raw) != 3 {
		t.Fatal("physical release failed to rearm")
	}
}

func TestRecordingZoomCollectorRepeatShortAndNewPoint(t *testing.T) {
	c := zoomTestCollector()
	for _, sample := range []struct {
		kind string
		at   float64
		x, y int32
	}{
		{"f2-down", .1, 0, 0}, {"f2-down", .12, 100, 100}, {"f2-up", .15, 100, 100},
		{"f2-down", .2, 400, 400}, {"f2-up", .22, 400, 400},
	} {
		zoomTestSend(c, zoomTestEvent(c, sample.kind, sample.at, sample.x, sample.y))
	}
	if len(c.raw) != 4 || c.raw[0].x != .25 || c.raw[2].x != .75 || c.raw[1].kind != "up" || c.held {
		t.Fatalf("repeat or fresh down changed anchors: %+v", c.raw)
	}
	if math.Abs(c.raw[1].at.Sub(c.raw[0].at).Seconds()-.05) > 1e-9 {
		t.Fatal("short hold stretched")
	}
}

func TestRecordingZoomCollectorPhysicalBoundaryInjectionAndLostEpoch(t *testing.T) {
	c := zoomTestCollector()
	outside := zoomTestEvent(c, "f2-down", .1, 600, 0)
	zoomTestSend(c, outside)
	zoomTestSend(c, zoomTestEvent(c, "f2-down", .11, 0, 0)) // autorepeat after invalid down
	zoomTestSend(c, zoomTestEvent(c, "f2-up", .12, 0, 0))
	injected := zoomTestEvent(c, "f2-down", .2, 0, 0)
	injected.Flags = 0x10
	zoomTestSend(c, injected)
	if len(c.raw) != 0 {
		t.Fatal("outside/injected keyboard input recorded")
	}
	zoomTestSend(c, zoomTestEvent(c, "f2-down", .3, -200, -100))
	c.observeEpoch(1, c.base.Add(350*time.Millisecond))
	repeat := zoomTestEvent(c, "f2-down", .36, 100, 100)
	repeat.Epoch = 1
	zoomTestSend(c, repeat)
	up := zoomTestEvent(c, "f2-up", .4, 100, 100)
	up.Epoch = 1
	zoomTestSend(c, up)
	if len(c.raw) != 2 || c.raw[0].x != 0 || c.raw[1].kind != "cancel" || c.held || !c.interrupted {
		t.Fatalf("loss did not cancel held state: %+v", c)
	}
	empty := zoomTestCollector()
	empty.observeEpoch(3, empty.base.Add(time.Second)) // the lost event may itself have been down
	fresh := zoomTestEvent(empty, "f2-down", 1.1, 0, 0)
	fresh.Epoch = 3
	zoomTestSend(empty, fresh)
	if len(empty.raw) != 0 {
		t.Fatal("autorepeat after a lost initial down became a new hold")
	}
	release := zoomTestEvent(empty, "f2-up", 1.2, 0, 0)
	release.Epoch = 3
	zoomTestSend(empty, release)
	fresh.Received = empty.base.Add(1300 * time.Millisecond)
	zoomTestSend(empty, fresh)
	if len(empty.raw) != 1 || !empty.held {
		t.Fatal("physical up did not rearm F2 after loss")
	}
}

func TestRecordingZoomCollectorDelayStopAndBadNativeTime(t *testing.T) {
	c := zoomTestCollector()
	e := zoomTestEvent(c, "f2-down", .2, 0, 0)
	e.DelayMillis = 13
	zoomTestSend(c, e)
	c.stop(c.base.Add(time.Second), "unexpected input owner exit")
	c.stop(c.base.Add(2*time.Second), "")
	if len(c.raw) != 2 || c.raw[1].kind != "cancel" || c.held || !c.interrupted || c.raw[0].at.Sub(c.base) != 187*time.Millisecond {
		t.Fatalf("stop/delay changed: %+v", c)
	}
	if c.clockReason != "" {
		t.Fatal(c.clockReason)
	}
	bad := zoomTestCollector()
	zoomTestSend(bad, zoomTestEvent(bad, "f2-down", .1, 0, 0))
	invalid := zoomTestEvent(bad, "f2-up", .2, 0, 0)
	invalid.DelayValid = false
	zoomTestSend(bad, invalid)
	bad.stop(bad.base.Add(time.Second), "")
	if bad.clockReason == "" || bad.held || len(bad.raw) != 2 || bad.raw[1].kind != "cancel" {
		t.Fatal("bad native time left zoom held")
	}
}

func zoomTestLog(l *recordingZoomLog) {
	_, _ = l.Write([]byte("[vist#0:0/bmp @ a] demuxer -> ist_index:0:0 type:video pkt_pts:1700000000000000\n[vost#0:0/libx264 @ a] encoder <- type:video frame_pts:0 time_base:1/30\n"))
}

func TestRecordingZoomLogFirstInvalidIsStickyAndStorageBounded(t *testing.T) {
	for _, first := range []string{
		"[vist#0:0/bmp @ a] demuxer -> ist_index:0:0 type:video pkt_pts:NOPTS\n",
		"[vost#0:0/libx264 @ a] encoder <- type:video frame_pts:NOPTS time_base:1/30\n",
	} {
		var l recordingZoomLog
		_, _ = l.Write([]byte(first))
		zoomTestLog(&l)
		if l.clock(time.Unix(1700000000, 0), 0).reason == "" {
			t.Fatal("later PTS replaced invalid first")
		}
	}
	var l recordingZoomLog
	fixture := "[vist#0:0/bmp @ a] demuxer -> ist_index:0:0 type:video pkt_pts:1700000000000000\n"
	for _, b := range []byte(fixture) {
		_, _ = l.Write([]byte{b})
	}
	_, _ = l.Write([]byte("[vost#0:0/libx264 @ a] encoder <- type:video frame_pts:0 time_base:1/30\n"))
	for i := 0; i < 2000; i++ {
		_, _ = l.Write([]byte("error tail: " + strings.Repeat("e", 100) + "\n"))
	}
	if l.clock(time.Unix(1700000000, 0), 0).reason != "" || len(l.bytes()) > recordingZoomLogTail+1000 || len(l.line) > recordingZoomLogLine {
		t.Fatalf("bounded parser failed: tail=%d line=%d", len(l.bytes()), len(l.line))
	}
	var oversized recordingZoomLog
	_, _ = oversized.Write([]byte(strings.Repeat("x", recordingZoomLogLine*2) + "\n"))
	zoomTestLog(&oversized)
	if oversized.clock(time.Unix(1700000000, 0), 0).reason == "" {
		t.Fatal("oversized first candidate was skipped")
	}
}

func TestRecordingZoomFinalMappingAndFailClosed(t *testing.T) {
	c := zoomTestCollector()
	z := &recordingZoomCapture{video: "test.mp4", collector: recordingZoomCollector{base: c.base, region: c.region}}
	zoomTestLog(&z.stderr)
	zoomTestSend(&z.collector, zoomTestEvent(&z.collector, "f2-down", .2, 0, 0))
	z.collector.stop(z.collector.base.Add(2*time.Second), "")
	source := ZoomSource{Name: "test.mp4", Bytes: 99, ModTimeNanos: 123, Width: 800, Height: 600, Duration: 1, FirstPTS: 0}
	doc := z.finalizedDocument(source, nil, true)
	if !doc.ClockTrusted || doc.State != "interrupted" || len(doc.Events) != 2 || math.Abs(doc.Events[0].Time-.2) > 1e-9 || doc.Events[1].Time != 1 {
		t.Fatalf("final PTS mapping/EOF cancel: %+v", doc)
	}
	if err := ValidateZoomSidecar(doc); err != nil {
		t.Fatal(err)
	}
	source.FirstPTS = .1
	doc = z.finalizedDocument(source, nil, false)
	if doc.ClockTrusted || doc.State != "disabled" || !strings.Contains(doc.Warning, "non-zero") {
		t.Fatal("nonzero first PTS enabled source-relative zoom")
	}
	source.FirstPTS = 0
	doc = z.finalizedDocument(source, errors.New("no first frame"), false)
	if doc.ClockTrusted || doc.State != "disabled" || doc.Warning == "" {
		t.Fatal("probe failure enabled zoom")
	}
	z.collector.clockReason = "wall jumped"
	doc = z.finalizedDocument(source, nil, false)
	if doc.ClockTrusted || doc.State != "disabled" {
		t.Fatal("wall jump enabled zoom")
	}
}

func TestRecordingZoomInputIntegrityFailsClosed(t *testing.T) {
	for _, failure := range []string{"lost-initial-down", "event-limit", "input-owner-failure"} {
		t.Run(failure, func(t *testing.T) {
			base := time.Unix(1700000000, 0)
			z := &recordingZoomCapture{video: "test.mp4", collector: recordingZoomCollector{base: base, region: PointRect{W: 800, H: 600}}}
			zoomTestLog(&z.stderr)
			switch failure {
			case "lost-initial-down":
				z.collector.observeEpoch(1, base.Add(time.Second))
			case "event-limit":
				for i := 0; i < DefaultZoomSpec().MaxEvents-1; i++ {
					z.collector.raw = append(z.collector.raw, recordingZoomRawEvent{kind: "up", at: base})
				}
				zoomTestSend(&z.collector, zoomTestEvent(&z.collector, "f2-down", .1, 0, 0))
			case "input-owner-failure":
				z.collector.stop(base.Add(time.Second), "input owner failed")
			}
			doc := z.finalizedDocument(ZoomSource{Name: "test.mp4", Bytes: 99, ModTimeNanos: 123, Width: 800, Height: 600, Duration: 2}, nil, true)
			if doc.ClockTrusted || doc.State != "disabled" || doc.Warning == "" {
				t.Fatalf("incomplete input enabled zoom: %+v", doc)
			}
		})
	}
}

func TestRecordingZoomSealDetectsUnconsumedQueueLoss(t *testing.T) {
	base := time.Unix(1700000000, 0)
	z := &recordingZoomCapture{video: "test.mp4", collector: recordingZoomCollector{base: base, region: PointRect{W: 800, H: 600}}}
	zoomTestLog(&z.stderr)
	bus := newRecordingInputBus(1)
	z.inputBus.Store(bus)
	bus.publish(zoomTestEvent(&z.collector, "f2-down", .1, 0, 0))
	bus.publish(zoomTestEvent(&z.collector, "f2-up", .2, 0, 0)) // lost, consumer has not run
	z.sealInput(base.Add(time.Second))
	doc := z.finalizedDocument(ZoomSource{Name: "test.mp4", Bytes: 99, ModTimeNanos: 123, Width: 800, Height: 600, Duration: 2}, nil, false)
	if doc.ClockTrusted || doc.State != "disabled" {
		t.Fatal("stop missed the pending overflow epoch")
	}
}

func TestRecordingZoomWriterDoesNotBlockProducerAndFinalWins(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var mu sync.Mutex
	var states []string
	w := newRecordingZoomWriter(func(doc ZoomSidecar) error {
		once.Do(func() { close(entered); <-release })
		mu.Lock()
		states = append(states, doc.State)
		mu.Unlock()
		return nil
	})
	w.checkpoint(ZoomSidecar{State: "recording"})
	<-entered
	for i := 0; i < 100; i++ {
		w.checkpoint(ZoomSidecar{State: "recording"})
	}
	done := make(chan error, 1)
	go func() { done <- w.finish(ZoomSidecar{State: "complete"}) }()
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(states) == 0 || states[len(states)-1] != "complete" {
		t.Fatalf("checkpoint overwrote final: %v", states)
	}
}
