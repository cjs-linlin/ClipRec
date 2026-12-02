package main

import (
	"fmt"
	"math"
	"testing"
	"time"
)

func TestRecordingEncoderRationalTimeBase(t *testing.T) {
	for _, sample := range []struct {
		text     string
		num, den int64
	}{
		{"1/30", 1, 30}, {"1001/30000", 1001, 30000},
		{"1001/60000", 1001, 60000}, {"1001/24000", 1001, 24000},
		{"2/60", 2, 60},
	} {
		t.Run(sample.text, func(t *testing.T) {
			line := "[vost#0:0/libx264 @ a] [enc:libx264 @ b] encoder <- type:video frame_pts:0 frame_pts_time:0 time_base:" + sample.text
			p, ok := firstRecordingEncoderPTS(line)
			if !ok || p.Ticks != 0 || p.Num != sample.num || p.Den != sample.den {
				t.Fatalf("valid encoder rational lost: %+v, ok=%v", p, ok)
			}
		})
	}
	for _, value := range []string{"", "0/30", "-1/30", "1/0", "1/-30", "1", "1/30/2", "x/30", "1/x", "2147483648/30", "1/2147483648", "999999999999999999999/30"} {
		t.Run("invalid="+value, func(t *testing.T) {
			line := "[vost#0:0/libx264 @ a] encoder <- type:video frame_pts:0 time_base:" + value
			if p, ok := firstRecordingEncoderPTS(line); ok {
				t.Fatalf("invalid AVRational accepted: %+v", p)
			}
		})
	}
}

func TestRecordingClockRationalFirstFrameAssociation(t *testing.T) {
	base := time.Unix(1700000000, 0)
	input := recordingPacketPTS{1700000000000000, 1, 1000000}
	for _, ticks := range []int64{0, 1} {
		t.Run(fmt.Sprint(ticks), func(t *testing.T) {
			clock := newRecordingClock(base, input, recordingPacketPTS{ticks, 1001, 30000}, 0)
			seconds, err := clock.seconds(recordingInputEvent{Received: base.Add(time.Second), DelayValid: true})
			if ticks == 0 && (err != nil || seconds != 1) {
				t.Fatalf("zero first frame in rational time base rejected: %v %v", seconds, err)
			}
			if ticks != 0 && err == nil {
				t.Fatal("nonzero first encoder frame enabled zoom")
			}
		})
	}
}

func TestRecordingZoomRealNTSCLogFinalization(t *testing.T) {
	// The first two lines are the real Stage5 failure, without user paths.
	const first = "[vist#0:0/bmp @ a] demuxer -> ist_index:0:0 type:video pkt_pts:1796143045027667 pkt_pts_time:1796143045.027667\n" +
		"[vost#0:0/libx264 @ a] [enc:libx264 @ b] encoder <- type:video frame_pts:0 frame_pts_time:0 time_base:1001/30000\n"
	base := time.UnixMicro(1796143044777667) // First captured frame is 250ms later.
	z := &recordingZoomCapture{video: "sample.mp4", collector: recordingZoomCollector{base: base, region: PointRect{W: 1154, H: 534}}}
	for _, b := range []byte(first) {
		_, _ = z.stderr.Write([]byte{b}) // Real stderr chunks may split any field.
	}
	zoomTestSend(&z.collector, zoomTestEvent(&z.collector, "f2-down", .5, 577, 267))
	zoomTestSend(&z.collector, zoomTestEvent(&z.collector, "f2-up", 1, 577, 267))
	z.collector.stop(base.Add(2*time.Second), "")
	doc := z.finalizedDocument(ZoomSource{Name: "sample.mp4", Bytes: 52448, ModTimeNanos: 123, Width: 1154, Height: 534, Duration: 13.013}, nil, false)
	if !doc.ClockTrusted || doc.State != "complete" || len(doc.Events) != 2 || doc.Warning != "" {
		t.Fatalf("real first-frame evidence disabled zoom: %+v", doc)
	}
	if math.Abs(doc.Events[0].Time-.25) > 1e-9 || math.Abs(doc.Events[1].Time-.75) > 1e-9 || doc.Events[0].X != .5 || doc.Events[0].Y != .5 {
		t.Fatalf("capture latency or anchor changed: %+v", doc.Events)
	}
	program, err := CompileZoomWithSpec(doc.Events, doc.Spec, doc.Source.Width, doc.Source.Height, doc.Source.Duration)
	if err != nil {
		t.Fatal(err)
	}
	if EvaluateZoom(program, .5).S != 1.5 || EvaluateZoom(program, 1).S != 1 {
		t.Fatal("finalized F2 interval did not reach zoom and restore")
	}
}
