package main

import (
	"math"
	"testing"
	"time"
)

func TestFoundationPhysicalCoordinates(t *testing.T) {
	r := PointRect{-1920, -240, 2560, 1440}
	for _, sample := range []struct {
		x, y   int32
		inside bool
		u, v   float64
	}{
		{-1920, -240, true, 0, 0}, {-640, 480, true, .5, .5}, {639, 1199, true, 2559.0 / 2560, 1439.0 / 1440},
		{-1921, 0, false, 0, 0}, {640, 0, false, 0, 0}, {0, 1200, false, 0, 0},
	} {
		point, inside := normalizeRecordingPoint(r, sample.x, sample.y)
		if inside != sample.inside || (inside && (math.Abs(point.U-sample.u) > 1e-12 || math.Abs(point.V-sample.v) > 1e-12)) {
			t.Fatalf("physical (%d,%d): %+v %v", sample.x, sample.y, point, inside)
		}
	}
	if _, ok := normalizeRecordingPoint(PointRect{W: 0, H: 100}, 0, 0); ok {
		t.Fatal("zero rectangle accepted")
	}
	// A physical midpoint remains .5 on any monitor scale.
	for _, scale := range []float64{1, 1.5, 2} {
		p, ok := normalizeRecordingPoint(PointRect{-1200, 0, 1200, 800}, -600, 400)
		if !ok || p.U != .5 || p.V != .5 {
			t.Fatalf("physical midpoint changed at scale %v", scale)
		}
	}
}
func TestFoundationNativeTimeWrap(t *testing.T) {
	if age, ok := recordingInputAge((1<<32)+5, 0xfffffff0); !ok || age != 21 {
		t.Fatalf("wrap: %d %v", age, ok)
	}
	if _, ok := recordingInputAge(100, 200); ok {
		t.Fatal("future/invalid time accepted")
	}
}
func TestFoundationQueueOverflowNeverWaits(t *testing.T) {
	bus := newRecordingInputBus(1)
	started := time.Now()
	for i := 0; i < 10000; i++ {
		bus.publish(recordingInputEvent{Kind: "left-down"})
	}
	if bus.dropped.Load() != 9999 || len(bus.events) != 1 {
		t.Fatal("overflow was not counted")
	}
	if time.Since(started) > time.Second {
		t.Fatal("queue publisher blocked")
	}
}
func TestFoundationFixedPTSProtocol(t *testing.T) {
	line := "[vist#0:0/bmp @ a] demuxer -> ist_index:0:0 type:video pkt_pts:1764567890123456 pkt_pts_time:1.76457e+09"
	p, ok := firstRecordingVideoPTS(line, 1000000)
	if !ok || p.Ticks != 1764567890123456 || p.Den != 1000000 {
		t.Fatal("integer epoch PTS lost precision")
	}
	stamp, err := p.unixTime()
	if err != nil || stamp.UnixMicro() != p.Ticks {
		t.Fatal("microsecond PTS conversion changed value")
	}
	for _, bad := range []string{
		"[aist#1:0] demuxer -> ist_index:1:0 type:audio pkt_pts:123",
		"[vist#0:0] demuxer+tsfixup -> ist_index:0:0 type:video pkt_pts:0",
		"[vist#0:0] demuxer -> ist_index:0:0 type:video pkt_pts:NOPTS",
		"[vist#0:0] demuxer -> ist_index:0:0 type:video pkt_pts_time:123",
	} {
		if _, ok := firstRecordingVideoPTS(bad, 1000000); ok {
			t.Fatalf("unsupported line accepted: %s", bad)
		}
	}
	e, ok := firstRecordingEncoderPTS("[vost#0:0/libx264 @ a] [enc:libx264 @ b] encoder <- type:video frame_pts:0 frame_pts_time:0 time_base:1/30")
	if !ok || e.Ticks != 0 || e.Den != 30 {
		t.Fatal("first encoded frame was not parsed")
	}
	if _, ok := firstRecordingEncoderPTS("[aost#0:1] encoder <- type:audio frame_pts:0 time_base:1/48000"); ok {
		t.Fatal("audio selected")
	}
}
func TestFoundationClockUsesPTSAndNativeEventTime(t *testing.T) {
	base := time.Unix(1700000000, 0)
	clock := newRecordingClock(base, recordingPacketPTS{1700000000000000, 1, 1000000}, recordingPacketPTS{0, 1, 30}, .25)
	e := recordingInputEvent{Received: base.Add(1257 * time.Millisecond), DelayMillis: 17, DelayValid: true}
	seconds, err := clock.seconds(e)
	if err != nil || math.Abs(seconds-1.49) > 1e-8 {
		t.Fatalf("event mapping: %f %v", seconds, err)
	}
	// Log arrival is deliberately not part of the clock interface.
	clock.sampleReading(base.Add(10*time.Second).UnixNano(), 10*time.Second)
	if clock.reason != "" {
		t.Fatal(clock.reason)
	}
	clock.sampleReading(base.Add(11*time.Second+20*time.Millisecond).UnixNano(), 11*time.Second)
	if _, err := clock.seconds(e); err == nil {
		t.Fatal("wall jump did not invalidate mapping")
	}
	clock.sampleReading(base.Add(12*time.Second).UnixNano(), 12*time.Second)
	if clock.reason == "" {
		t.Fatal("invalid mapping silently recovered")
	}
}
func TestFoundationClockRejectsMissingAndUnmatchedFrames(t *testing.T) {
	base := time.Unix(1700000000, 0)
	for _, clock := range []*recordingClock{
		newRecordingClock(base, recordingPacketPTS{}, recordingPacketPTS{}, 0),
		newRecordingClock(base, recordingPacketPTS{1700000000000000, 1, 1000000}, recordingPacketPTS{1, 1, 30}, 0),
		newRecordingClock(base, recordingPacketPTS{1700000000000000, 1, 1000000}, recordingPacketPTS{0, 1, 30}, math.NaN()),
	} {
		if _, err := clock.seconds(recordingInputEvent{Received: base, DelayValid: true}); err == nil {
			t.Fatal("unproven mapping accepted")
		}
	}
}
