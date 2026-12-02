package main

import (
	"math"
	"testing"
	"time"
)

func clickTestEvent(kind string, tick uint32, x, y int32, at time.Time) recordingInputEvent {
	return recordingInputEvent{Kind: kind, SystemTick: tick, X: x, Y: y, HasPoint: true, Received: at, DelayValid: true}
}
func clickTestModel() recordingClickModel {
	return recordingClickModel{doubleMillis: 500, doubleWidth: 4, doubleHeight: 4}
}
func clickTestPolicy() recordingClickPolicy {
	return recordingClickPolicy{Region: PointRect{-200, -100, 800, 600}, Toolbar: PointRect{20, 20, 150, 56}}
}

func TestClickImmediateSingleDoubleAndTriple(t *testing.T) {
	now := time.Unix(1700000000, 0)
	m := clickTestModel()
	p := clickTestPolicy()
	m.input(clickTestEvent("left-down", 100, 0, 0, now), p, now)
	if m.metrics.Singles != 1 || m.prune(now) != 1 {
		t.Fatal("first down was not immediate")
	}
	m.input(clickTestEvent("left-up", 120, 0, 0, now.Add(20*time.Millisecond)), p, now.Add(20*time.Millisecond))
	m.input(clickTestEvent("left-down", 250, 1, 0, now.Add(150*time.Millisecond)), p, now.Add(150*time.Millisecond))
	if m.metrics.Doubles != 1 || m.prune(now.Add(150*time.Millisecond)) != 1 || !m.pulses[0].Strong {
		t.Fatal("second down did not upgrade existing pulse")
	}
	m.input(clickTestEvent("left-up", 270, 1, 0, now.Add(170*time.Millisecond)), p, now.Add(170*time.Millisecond))
	m.input(clickTestEvent("left-down", 350, 0, 0, now.Add(250*time.Millisecond)), p, now.Add(250*time.Millisecond))
	if m.metrics.Singles != 2 || m.metrics.Doubles != 1 {
		t.Fatal("third click did not start a new pair")
	}
}
func TestClickDoubleSettingsReleaseAndWrapping(t *testing.T) {
	for _, sample := range []struct {
		name    string
		secondX int32
		delta   uint32
		release bool
		want    bool
	}{
		{"max-time-left-edge", -2, 500, true, true}, {"right-exclusive", 2, 100, true, false},
		{"past-time", 0, 501, true, false}, {"without-up", 0, 100, false, false},
	} {
		t.Run(sample.name, func(t *testing.T) {
			now := time.Now()
			m := clickTestModel()
			p := clickTestPolicy()
			m.input(clickTestEvent("left-down", 0xfffffff0, 0, 0, now), p, now)
			if sample.release {
				m.input(clickTestEvent("left-up", 0xfffffff1, 0, 0, now), p, now)
			}
			m.input(clickTestEvent("left-down", uint32(0xfffffff0+uint64(sample.delta)), sample.secondX, 0, now.Add(time.Duration(sample.delta)*time.Millisecond)), p, now.Add(time.Duration(sample.delta)*time.Millisecond))
			if (m.metrics.Doubles == 1) != sample.want {
				t.Fatalf("double=%d", m.metrics.Doubles)
			}
		})
	}
}
func TestClickFiltersResetEpochAndLongGaps(t *testing.T) {
	now := time.Now()
	p := clickTestPolicy()
	m := clickTestModel()
	first := clickTestEvent("left-down", 10, 0, 0, now)
	m.input(first, p, now)
	m.input(clickTestEvent("left-up", 11, 0, 0, now), p, now)
	m.observeEpoch(1)
	old := clickTestEvent("left-down", 12, 0, 0, now)
	m.input(old, p, now)
	accepted := clickTestEvent("left-down", 13, 0, 0, now)
	accepted.Epoch = 1
	m.input(accepted, p, now)
	if m.metrics.Doubles != 0 {
		t.Fatal("epoch loss retained double pairing")
	}
	for _, point := range [][2]int32{{30, 30}, {600, 0}, {-201, 0}} {
		e := clickTestEvent("left-down", 14, point[0], point[1], now)
		e.Epoch = 1
		before := m.metrics.Singles
		m.input(e, p, now)
		if m.metrics.Singles != before {
			t.Fatal("toolbar/outside was accepted")
		}
	}
	e := clickTestEvent("left-down", 15, 0, 0, now.Add(-time.Second))
	e.Epoch = 1
	m.input(e, p, now)
	if m.metrics.Stale != 1 {
		t.Fatal("delayed input flashed")
	}
	// A long valid forward gap must not permanently reject later clicks.
	for _, tick := range []uint32{120000, 120001} {
		e := clickTestEvent("right-down", tick, 0, 0, now)
		e.Epoch = 1
		m.input(e, p, now)
	}
	if m.metrics.Singles < 4 {
		t.Fatal("long gap stopped feedback")
	}
}
func TestClickRasterAlphaEdgesAndLifetime(t *testing.T) {
	now := time.Now()
	region := PointRect{-50, -50, 100, 100}
	pixels := make([]byte, clickSurfaceSize*clickSurfaceSize*4)
	for _, strong := range []bool{false, true} {
		p := recordingClickPulse{ID: 1, X: -50, Y: -50, Born: now, Strong: strong}
		if !renderRecordingClick(p, region, now.Add(60*time.Millisecond), pixels) {
			t.Fatal("live pulse not drawn")
		}
		nonzero := 0
		for y := 0; y < clickSurfaceSize; y++ {
			for x := 0; x < clickSurfaceSize; x++ {
				i := (y*clickSurfaceSize + x) * 4
				a := pixels[i+3]
				if pixels[i] > a || pixels[i+1] > a || pixels[i+2] > a {
					t.Fatal("not premultiplied")
				}
				if (x < clickSurfaceSize/2 || y < clickSurfaceSize/2) && a != 0 {
					t.Fatal("pixels escaped recording edge")
				}
				if a > 0 {
					nonzero++
				}
			}
		}
		if nonzero == 0 {
			t.Fatal("edge pulse vanished")
		}
		duration := clickSingleDuration
		if strong {
			duration = clickDoubleDuration
		}
		if renderRecordingClick(p, region, now.Add(duration), pixels) {
			t.Fatal("expired pulse remains")
		}
		for _, value := range pixels {
			if value != 0 {
				t.Fatal("old pixels remained at end")
			}
		}
	}
}
func TestClickPoolIsBounded(t *testing.T) {
	now := time.Now()
	m := clickTestModel()
	for i := 0; i < 30; i++ {
		e := clickTestEvent("left-down", uint32(i), int32(-100+i), 0, now)
		m.input(e, clickTestPolicy(), now)
	}
	if m.prune(now) != clickPoolSize || m.metrics.PeakLive != clickPoolSize {
		t.Fatal("unbounded or missing pulse pool")
	}
	if m.prune(now.Add(300*time.Millisecond)) != 0 {
		t.Fatal("pulse pool did not drain")
	}
}

func TestHighContrastClickColorFlashAndDoubleRings(t *testing.T) {
	now := time.Now()
	region := PointRect{-100, -100, 200, 200}
	pixels := make([]byte, clickSurfaceSize*clickSurfaceSize*4)
	p := recordingClickPulse{ID: 1, Born: now}
	if !renderRecordingClick(p, region, now, pixels) {
		t.Fatal("initial click not rendered")
	}
	center := ((clickSurfaceSize/2)*clickSurfaceSize + clickSurfaceSize/2) * 4
	if pixels[center+2] < 220 || pixels[center+1] < 210 || pixels[center+3] < 220 {
		t.Fatal("initial bright center flash missing")
	}
	if !renderRecordingClick(p, region, now.Add(90*time.Millisecond), pixels) || pixels[center+3] != 0 {
		t.Fatal("center flash outlived its short lifetime")
	}
	for _, strong := range []bool{false, true} {
		p.Strong = strong
		renderRecordingClick(p, region, now.Add(90*time.Millisecond), pixels)
		rings, inside := 0, false
		for x := clickSurfaceSize / 2; x < clickSurfaceSize; x++ {
			i := ((clickSurfaceSize/2)*clickSurfaceSize + x) * 4
			lit := pixels[i+3] > 30
			if lit && !inside {
				rings++
			}
			inside = lit
			if lit {
				a := float64(pixels[i+3])
				if math.Abs(float64(pixels[i+2])/a-220.0/255) > .025 || math.Abs(float64(pixels[i+1])/a-38.0/255) > .025 || pixels[i] != pixels[i+1] {
					t.Fatal("click ring is not #DC2626 or was premultiplied twice")
				}
			}
		}
		want := 1
		if strong {
			want = 2
		}
		if rings != want {
			t.Fatalf("double=%v rings=%d want=%d", strong, rings, want)
		}
		if !renderRecordingClick(p, region, now.Add(279*time.Millisecond), pixels) || renderRecordingClick(p, region, now.Add(280*time.Millisecond), pixels) {
			t.Fatal("click lifetime is not exactly 280ms")
		}
	}
}

func TestClickLargeOpaqueRingRemainsHighContrastBeforeFade(t *testing.T) {
	born := time.Unix(1700000000, 0)
	p := recordingClickPulse{ID: 1, Born: born}
	pixels := make([]byte, clickSurfaceSize*clickSurfaceSize*4)
	region := PointRect{-100, -100, 200, 200}
	for _, age := range []time.Duration{0, 90 * time.Millisecond, 150 * time.Millisecond} {
		if !renderRecordingClick(p, region, born.Add(age), pixels) {
			t.Fatal("visible ring missing")
		}
		maxAlpha, maxRed := byte(0), byte(0)
		for x := clickSurfaceSize/2 + 6; x < clickSurfaceSize; x++ {
			i := ((clickSurfaceSize/2)*clickSurfaceSize + x) * 4
			if pixels[i+3] > maxAlpha {
				maxAlpha, maxRed = pixels[i+3], pixels[i+2]
			}
		}
		if maxAlpha < 242 || maxRed < 205 {
			t.Fatalf("age=%v alpha=%d red=%d; initial ring is too faint", age, maxAlpha, maxRed)
		}
	}
	for _, strong := range []bool{false, true} {
		p.Strong = strong
		renderRecordingClick(p, region, born.Add(150*time.Millisecond), pixels)
		left, right := clickSurfaceSize, -1
		for y := 0; y < clickSurfaceSize; y++ {
			for x := 0; x < clickSurfaceSize; x++ {
				if pixels[(y*clickSurfaceSize+x)*4+3] >= 200 {
					left = min(left, x)
					right = max(right, x)
				}
			}
		}
		if diameter := right - left + 1; diameter < 70 || diameter > 90 {
			t.Fatalf("strong=%v diameter=%d", strong, diameter)
		}
		// The right outer ring's coverage is 4–5 physical pixels, independent
		// of the inner ring and of the now-expired center flash.
		lit := 0
		for x := clickSurfaceSize/2 + 30; x < clickSurfaceSize; x++ {
			if pixels[((clickSurfaceSize/2)*clickSurfaceSize+x)*4+3] > 100 {
				lit++
			}
		}
		if lit < 4 || lit > 5 {
			t.Fatalf("outer ring width=%d", lit)
		}
	}
	renderRecordingClick(p, region, born.Add(240*time.Millisecond), pixels)
	maxAlpha := byte(0)
	for i := 3; i < len(pixels); i += 4 {
		maxAlpha = max(maxAlpha, pixels[i])
	}
	if maxAlpha == 0 || maxAlpha >= 242 {
		t.Fatal("tail does not fade smoothly")
	}
}

func TestClickFadingPixelsArePremultipliedOnlyOnce(t *testing.T) {
	born := time.Unix(1700000000, 0)
	pixels := make([]byte, clickSurfaceSize*clickSurfaceSize*4)
	renderRecordingClick(recordingClickPulse{ID: 1, Born: born, Strong: true}, PointRect{-100, -100, 200, 200}, born.Add(230*time.Millisecond), pixels)
	checked := 0
	for i := 0; i < len(pixels); i += 4 {
		a := float64(pixels[i+3])
		if a < 32 || a > 150 {
			continue
		}
		if math.Abs(float64(pixels[i+2])/a-220.0/255) > .025 || math.Abs(float64(pixels[i+1])/a-38.0/255) > .025 || pixels[i] != pixels[i+1] {
			t.Fatal("fading red has an extra alpha multiplication")
		}
		checked++
	}
	if checked < 50 {
		t.Fatal("insufficient low-alpha ring samples")
	}
}
