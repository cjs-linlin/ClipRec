package main

import (
	"math"
	"strings"
	"time"
)

const (
	clickSurfaceSize    = 96
	clickPoolSize       = 6
	clickInputMaxAge    = 250 * time.Millisecond
	clickSingleDuration = 280 * time.Millisecond
	clickDoubleDuration = 280 * time.Millisecond
)

type recordingClickPolicy struct{ Region, Toolbar PointRect }
type recordingClickMetrics struct {
	Transitions, Singles, Doubles, Filtered, Stale, PeakLive uint64
}
type recordingClickPulse struct {
	ID     uint64
	X, Y   int32
	Born   time.Time
	Strong bool
}
type recordingClickModel struct {
	pulses                    [clickPoolSize]recordingClickPulse
	metrics                   recordingClickMetrics
	epoch, nextID             uint64
	doubleMillis              uint32
	doubleWidth, doubleHeight int64
	lastTick                  uint32
	hasTick                   bool
	candidate                 struct {
		button   string
		released bool
		tick     uint32
		x, y     int32
		pulse    uint64
	}
}

func (m *recordingClickModel) resetPair() { m.candidate.button = ""; m.candidate.released = false }
func (m *recordingClickModel) observeEpoch(epoch uint64) {
	if epoch != m.epoch {
		m.epoch = epoch
		m.resetPair()
		m.hasTick = false
	}
}
func containsPhysicalPoint(rect PointRect, x, y int32) bool {
	_, ok := normalizeRecordingPoint(rect, x, y)
	return ok
}
func (m *recordingClickModel) closeEnough(x, y, a, b int32) bool {
	dx, dy := int64(x)-int64(a)+m.doubleWidth/2, int64(y)-int64(b)+m.doubleHeight/2
	return dx >= 0 && dy >= 0 && dx < m.doubleWidth && dy < m.doubleHeight
}
func (m *recordingClickModel) input(event recordingInputEvent, policy recordingClickPolicy, now time.Time) {
	m.metrics.Transitions++
	if event.Epoch != m.epoch {
		m.resetPair()
		m.metrics.Filtered++
		return
	}
	down, up := strings.HasSuffix(event.Kind, "-down"), strings.HasSuffix(event.Kind, "-up")
	if (!strings.HasPrefix(event.Kind, "left-") && !strings.HasPrefix(event.Kind, "right-")) || (!down && !up) ||
		!event.HasPoint || event.Flags&1 != 0 || !containsPhysicalPoint(policy.Region, event.X, event.Y) ||
		containsPhysicalPoint(policy.Toolbar, event.X, event.Y) {
		m.resetPair()
		m.metrics.Filtered++
		return
	}
	age := now.Sub(event.Received) + time.Duration(event.DelayMillis)*time.Millisecond
	if !event.DelayValid || age < 0 || age >= clickInputMaxAge ||
		(m.hasTick && uint32(event.SystemTick-m.lastTick) > 0x80000000) {
		m.resetPair()
		m.metrics.Stale++
		return
	}
	m.lastTick, m.hasTick = event.SystemTick, true
	button := strings.SplitN(event.Kind, "-", 2)[0]
	if up {
		if m.candidate.button == button && m.closeEnough(event.X, event.Y, m.candidate.x, m.candidate.y) {
			m.candidate.released = true
		} else {
			m.resetPair()
		}
		return
	}
	strong := m.candidate.button == button && m.candidate.released &&
		uint32(event.SystemTick-m.candidate.tick) <= m.doubleMillis &&
		m.closeEnough(event.X, event.Y, m.candidate.x, m.candidate.y)
	slot := -1
	if strong {
		for i := range m.pulses {
			if m.pulses[i].ID == m.candidate.pulse {
				slot = i
				break
			}
		}
		m.metrics.Doubles++
	} else {
		m.metrics.Singles++
	}
	if slot < 0 {
		m.prune(now)
		for i := range m.pulses {
			if m.pulses[i].ID == 0 {
				slot = i
				break
			}
		}
	}
	if slot < 0 {
		slot = 0
		for i := range m.pulses {
			if m.pulses[i].Born.Before(m.pulses[slot].Born) {
				slot = i
			}
		}
	}
	m.nextID++
	m.pulses[slot] = recordingClickPulse{ID: m.nextID, X: event.X, Y: event.Y, Born: event.Received.Add(-time.Duration(event.DelayMillis) * time.Millisecond), Strong: strong}
	if strong {
		m.resetPair()
	} else {
		m.candidate.button = button
		m.candidate.released = false
		m.candidate.tick = event.SystemTick
		m.candidate.x, m.candidate.y, m.candidate.pulse = event.X, event.Y, m.nextID
	}
	if live := uint64(m.prune(now)); live > m.metrics.PeakLive {
		m.metrics.PeakLive = live
	}
}

func (m *recordingClickModel) prune(now time.Time) int {
	live := 0
	for i := range m.pulses {
		p := &m.pulses[i]
		duration := clickSingleDuration
		if p.Strong {
			duration = clickDoubleDuration
		}
		if p.ID != 0 && now.Sub(p.Born) >= duration {
			p.ID = 0
		}
		if p.ID != 0 {
			live++
		}
	}
	return live
}
func clampClick(value float64) float64 { return math.Max(0, math.Min(1, value)) }

// Small CPU-only raster. Pixels are premultiplied BGRA; the center is never
// shifted when the window straddles an edge of the physical recording area.
func renderRecordingClick(p recordingClickPulse, region PointRect, now time.Time, pixels []byte) bool {
	clear(pixels)
	duration := clickSingleDuration
	if p.Strong {
		duration = clickDoubleDuration
	}
	age := now.Sub(p.Born)
	if p.ID == 0 || age < 0 || age >= duration || len(pixels) != clickSurfaceSize*clickSurfaceSize*4 {
		return false
	}
	t := float64(age) / float64(duration)
	// The native surface already uses AC_SRC_ALPHA with constant alpha 255.
	// Keep the first half visibly opaque; only premultiply RGB once below.
	// A 42px radius plus the 4.5px stroke stays inside the 96px surface.
	radius := 8 + 34*(1-math.Pow(1-t, 3))
	fade := clampClick((t - .55) / .45)
	opacity := .99 * (1 - fade*fade*(3-2*fade))
	for y := 0; y < clickSurfaceSize; y++ {
		for x := 0; x < clickSurfaceSize; x++ {
			sx, sy := int64(p.X)+int64(x-clickSurfaceSize/2), int64(p.Y)+int64(y-clickSurfaceSize/2)
			if sx < int64(region.X) || sy < int64(region.Y) || sx >= int64(region.X)+int64(region.W) || sy >= int64(region.Y)+int64(region.H) {
				continue
			}
			distance := math.Hypot(float64(x-clickSurfaceSize/2)+.5, float64(y-clickSurfaceSize/2)+.5)
			coverage := clampClick(2.75 - math.Abs(distance-radius)) // 4.5px plus antialiasing.
			if p.Strong {
				coverage = math.Max(coverage, clampClick(2.75-math.Abs(distance-radius*.58)))
			}
			alpha := opacity * coverage
			i := (y*clickSurfaceSize + x) * 4
			recordingPixelOver(pixels, i, 220, 38, 38, alpha)
			if age < 65*time.Millisecond {
				flash := .99 * (1 - float64(age)/float64(65*time.Millisecond))
				recordingPixelOver(pixels, i, 220, 38, 38, flash*clampClick(5.5-distance))
				recordingPixelOver(pixels, i, 255, 245, 245, flash*clampClick(2.5-distance))
			}
		}
	}
	return true
}
