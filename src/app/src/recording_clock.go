package main

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Fixed-version diagnostic protocol, not a production dependency on debug_ts.
// Integer ticks are retained: epoch PTS must never round through a float.
type recordingPacketPTS struct {
	Ticks int64 `json:"ticks"`
	Num   int64 `json:"timeBaseNum"`
	Den   int64 `json:"timeBaseDen"`
}

func (p recordingPacketPTS) unixTime() (time.Time, error) {
	if p.Num != 1 || p.Den < 1 || p.Den > 1000000000 || p.Ticks < 0 {
		return time.Time{}, errors.New("unsupported input PTS/time base")
	}
	return time.Unix(p.Ticks/p.Den, p.Ticks%p.Den*1000000000/p.Den), nil
}

func firstRecordingVideoPTS(line string, denominator int64) (recordingPacketPTS, bool) {
	// ist_index selects the desktop video, not a later audio input/tsfixup.
	if !strings.Contains(line, "] demuxer -> ist_index:0:0 type:video ") {
		return recordingPacketPTS{}, false
	}
	for _, field := range strings.Fields(line) {
		if strings.HasPrefix(field, "pkt_pts:") {
			n, err := strconv.ParseInt(strings.TrimPrefix(field, "pkt_pts:"), 10, 64)
			if err == nil && n >= 0 && denominator > 0 {
				return recordingPacketPTS{n, 1, denominator}, true
			}
		}
	}
	return recordingPacketPTS{}, false
}

func firstRecordingEncoderPTS(line string) (recordingPacketPTS, bool) {
	if !strings.Contains(line, "[vost#0:0/") || !strings.Contains(line, " encoder <- type:video ") {
		return recordingPacketPTS{}, false
	}
	var ticks int64
	var num, den int64
	found := false
	for _, field := range strings.Fields(line) {
		if strings.HasPrefix(field, "frame_pts:") {
			n, err := strconv.ParseInt(strings.TrimPrefix(field, "frame_pts:"), 10, 64)
			if err != nil {
				return recordingPacketPTS{}, false
			}
			ticks, found = n, true
		}
		if strings.HasPrefix(field, "time_base:") {
			// FFmpeg may infer 30000/1001 fps for gdigrab even when capture
			// requests 30 fps. Retain the complete positive AVRational; a
			// zero first-frame PTS is zero for either rational time base.
			numerator, denominator, ok := strings.Cut(strings.TrimPrefix(field, "time_base:"), "/")
			if !ok {
				return recordingPacketPTS{}, false
			}
			var err error
			num, err = strconv.ParseInt(numerator, 10, 32)
			if err != nil {
				return recordingPacketPTS{}, false
			}
			den, err = strconv.ParseInt(denominator, 10, 32)
			if err != nil {
				return recordingPacketPTS{}, false
			}
		}
	}
	return recordingPacketPTS{ticks, num, den}, found && ticks >= 0 && num > 0 && den > 0
}

type recordingClock struct {
	base         time.Time // Includes the Go/QPC monotonic reading.
	firstInput   time.Time
	firstOutput  float64
	maxWallDrift time.Duration
	reason       string
}

func newRecordingClock(base time.Time, input recordingPacketPTS, encoder recordingPacketPTS, firstOutput float64) *recordingClock {
	c := &recordingClock{base: base, firstOutput: firstOutput}
	var err error
	c.firstInput, err = input.unixTime()
	if err != nil {
		c.reason = err.Error()
		return c
	}
	// The probe has no video filters, B frames or fps conversion. Require its
	// first encoder frame to be the normalized first input, then verify the
	// actual file PTS separately. Unknown/missing evidence fails closed.
	if encoder.Ticks != 0 || encoder.Num <= 0 || encoder.Num > math.MaxInt32 || encoder.Den <= 0 || encoder.Den > math.MaxInt32 {
		c.reason = "first input/encoded frame association is not proven"
		return c
	}
	if math.IsNaN(firstOutput) || math.IsInf(firstOutput, 0) || firstOutput < 0 {
		c.reason = "missing output presentation PTS"
		return c
	}
	if delta := c.firstInput.Sub(base).Abs(); delta > time.Minute {
		c.reason = "input PTS is not near the recording UTC sample"
	}
	return c
}

func (c *recordingClock) sample(now time.Time) {
	// Sub uses monotonic time; UnixNano uses wall time. A discontinuity makes
	// UTC bridging unsafe, regardless of later samples returning to normal.
	c.sampleReading(now.UnixNano(), now.Sub(c.base))
}
func (c *recordingClock) sampleReading(wallNanos int64, elapsed time.Duration) {
	drift := time.Duration(wallNanos-c.base.UnixNano()) - elapsed
	if drift < 0 {
		drift = -drift
	}
	if drift > c.maxWallDrift {
		c.maxWallDrift = drift
	}
	if drift > 5*time.Millisecond {
		c.reason = "wall clock changed relative to monotonic time"
	}
}
func (c *recordingClock) seconds(e recordingInputEvent) (float64, error) {
	if c.reason != "" {
		return 0, errors.New(c.reason)
	}
	if !e.DelayValid {
		return 0, errors.New("native event time could not be unwrapped")
	}
	// Callback delay is measured, not silently called the event occurrence.
	eventDelta := e.Received.Sub(c.base) - time.Duration(e.DelayMillis)*time.Millisecond
	value := c.base.Sub(c.firstInput).Seconds() + eventDelta.Seconds() + c.firstOutput
	if value < c.firstOutput {
		return 0, fmt.Errorf("event preceded first video frame: %.6f", value)
	}
	return value, nil
}
