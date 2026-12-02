package main

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

type recordingPreviewFrame struct {
	View    ZoomViewport
	Active  bool
	Toolbar PointRect
}

// The LL hook supplies source-screen coordinates. The visible F2 cursor is
// forward(source), since cursor and source pixels are scaled together. Only
// coordinates originating in a visible view are inverted; inverting LL raw
// input again would move an annotation away from its visible cursor.
type recordingViewTransform struct {
	Region PointRect
	View   ZoomViewport
}

var presentedRecordingView atomic.Pointer[recordingViewTransform]

func (t recordingViewTransform) visible(x, y float64) (float64, float64) {
	return float64(t.Region.X) + (x-float64(t.Region.X))*t.View.SX - float64(t.View.X), float64(t.Region.Y) + (y-float64(t.Region.Y))*t.View.SY - float64(t.View.Y)
}
func (t recordingViewTransform) source(x, y float64) (float64, float64) {
	return float64(t.Region.X) + (x-float64(t.Region.X)+float64(t.View.X))/t.View.SX, float64(t.Region.Y) + (y-float64(t.Region.Y)+float64(t.View.Y))/t.View.SY
}

func recordingPreviewToolbarHit(r, toolbar PointRect, v ZoomViewport, x, y int32) bool {
	t := recordingViewTransform{r, v}
	vx, vy := t.visible(float64(x), float64(y))
	inside := func(px, py float64) bool {
		return toolbar.W > 0 && toolbar.H > 0 && px >= float64(toolbar.X) && px < float64(toolbar.X+toolbar.W) && py >= float64(toolbar.Y) && py < float64(toolbar.Y+toolbar.H)
	}
	return inside(float64(x), float64(y)) || inside(vx, vy)
}

type recordingPreview struct {
	stop, done chan struct{}
	once       sync.Once
}

func (p *recordingPreview) Stop() {
	if p != nil {
		p.once.Do(func() { close(p.stop) })
	}
}
func (p *recordingPreview) Done() <-chan struct{} { return p.done }

type recordingPreviewBackend interface {
	open(PointRect) error
	step(recordingPreviewFrame) (bool, error)
	hide() error
	close() error
}

// Set by the Windows module without calling any native API at initialization.
var recordingPreviewNativeFactory func() recordingPreviewBackend

func startRecordingPreview(region PointRect, frame func(time.Time) recordingPreviewFrame, cancel func(), report func(error)) *recordingPreview {
	var b recordingPreviewBackend
	if recordingPreviewNativeFactory != nil {
		b = recordingPreviewNativeFactory()
	}
	return startRecordingPreviewBackend(region, frame, cancel, report, b, recordingVisualFrameInterval)
}
func startRecordingPreviewBackend(region PointRect, frame func(time.Time) recordingPreviewFrame, cancel func(), report func(error), b recordingPreviewBackend, interval time.Duration) *recordingPreview {
	p := &recordingPreview{stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(p.done)
		var result error
		defer func() {
			if x := recover(); x != nil {
				result = errors.Join(result, fmt.Errorf("recording preview panic: %v", x))
			}
			if b != nil {
				result = errors.Join(result, b.close())
			}
			if cancel != nil {
				cancel()
			}
			if result != nil {
				if report != nil {
					report(result)
				}
			}
		}()
		if region.W < 1 || region.H < 1 || region.W > 16384 || region.H > 16384 || int64(region.W)*int64(region.H) > 64*1024*1024 || frame == nil || b == nil {
			result = errors.New("invalid/unavailable recording preview")
			return
		}
		select {
		case <-p.stop:
			return
		default:
		}
		if result = b.open(region); result != nil {
			return
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		suspended := false
		for {
			select {
			case <-p.stop:
				return
			case <-ticker.C:
				f := frame(time.Now()) // never evaluate against an accumulated ticker timestamp.
				if suspended {
					if f.Active {
						continue
					}
					suspended = false
				}
				if !f.Active || f.View.SX <= 1 {
					if result = b.hide(); result != nil {
						return
					}
					continue
				}
				if result = validateRecordingPreviewView(region, f.View); result != nil {
					return
				}
				var boundary bool
				boundary, result = b.step(f)
				if result != nil {
					return
				}
				if boundary {
					if result = b.hide(); result != nil {
						return
					}
					suspended = true
					if cancel != nil {
						cancel()
					}
				}
			}
		}
	}()
	return p
}
func validateRecordingPreviewView(r PointRect, v ZoomViewport) error {
	finite := func(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }
	if !finite(v.SX) || !finite(v.SY) || !finite(v.TX) || !finite(v.TY) || v.Width < r.W || v.Height < r.H || v.Width > r.W*4+2 || v.Height > r.H*4+2 || v.X < 0 || v.Y < 0 || v.X > v.Width-r.W || v.Y > v.Height-r.H || math.Abs(v.SX-float64(v.Width)/float64(r.W)) > 1e-12 || math.Abs(v.SY-float64(v.Height)/float64(r.H)) > 1e-12 || math.Abs(v.TX+float64(v.X)/float64(r.W)) > 1e-12 || math.Abs(v.TY+float64(v.Y)/float64(r.H)) > 1e-12 {
		return errors.New("recording preview viewport disagrees with quantized source model")
	}
	return nil
}
func recordingPreviewBoundary(r, toolbar PointRect, v ZoomViewport, x, y int32) bool {
	inside := func(q PointRect, px, py float64) bool {
		return q.W > 0 && q.H > 0 && px >= float64(q.X) && py >= float64(q.Y) && px < float64(q.X)+float64(q.W) && py < float64(q.Y)+float64(q.H)
	}
	xf, yf := float64(x), float64(y)
	vx := float64(r.X) + (xf-float64(r.X))*v.SX - float64(v.X)
	vy := float64(r.Y) + (yf-float64(r.Y))*v.SY - float64(v.Y)
	return !inside(r, xf, yf) || !inside(r, vx, vy) || inside(toolbar, xf, yf) || inside(toolbar, vx, vy)
}

// Shared with the real no-window guardian and exercised with fake calls.
// Recovery remains sticky after a lease expires: a paused owner can still
// complete an already-admitted hide, so one successful show is not retirement.
type recordingPreviewRecovery struct{ recovering bool }

func (g *recordingPreviewRecovery) action(parent, noFuture, armed, cancel bool, epoch uint64, now, lease int64) (restore, exit bool) {
	if !parent || noFuture {
		if armed || epoch != 0 || g.recovering {
			return true, false
		}
		return false, true
	}
	if cancel || (armed && now >= lease) {
		g.recovering = true
	}
	return g.recovering, false
}
func recordingPreviewRestoreVerified(api, query bool, flags uint32, cursor uintptr) bool {
	// CURSOR_SHOWING belongs to the source application's cursor/show-count.
	// Restoring our Mag hide must not force an application-hidden cursor on.
	return api && query
}
func recordingPreviewRecoveryFinished(parentAlive, noFutureHide, restored bool, logErr error) (bool, error) {
	return restored && (!parentAlive || noFutureHide), logErr
}
