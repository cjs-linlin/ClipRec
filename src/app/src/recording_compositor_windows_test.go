//go:build windows

package main

import (
	"bytes"
	"image"
	"image/draw"
	"math"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

func TestRecordingAnnotationPublicationIsImmutableAndSourceRelative(t *testing.T) {
	previous, previousView := recordingAnnotationState.Load(), presentedRecordingView.Load()
	tools, state, selection := recordTools, toolbarState, selected
	defer func() {
		recordingAnnotationState.Store(previous)
		presentedRecordingView.Store(previousView)
		recordTools, toolbarState, selected = tools, state, selection
	}()
	presentedRecordingView.Store(nil)
	born := time.Unix(1700000000, 0)
	selected = PointRect{-500, -300, 1000, 700}
	recordTools = recordingToolRuntime{active: true, born: born}
	toolbarState = recordingToolState{dragging: true, placing: true, annotation: annotationFrame, dragRect: PointRect{-450, -240, 100, 80}}
	publishRecordingAnnotation(born)
	first := recordingAnnotationState.Load()
	want := PointRect{-456, -246, 112, 92}
	if first == nil || first.Bounds != want || !first.Held || !first.Visible || first.Region != selected {
		t.Fatal("snapshot lost physical source coordinates")
	}
	toolbarState.dragRect.X += 25
	publishRecordingAnnotation(born.Add(time.Millisecond))
	second := recordingAnnotationState.Load()
	if first == second || first.Bounds != want || second.Bounds.X != want.X+25 {
		t.Fatal("published snapshot mutated across owner threads")
	}
	recordTools.active = false
	publishRecordingAnnotation(born.Add(2 * time.Millisecond))
	if recordingAnnotationState.Load().Visible {
		t.Fatal("stopped tools left a live annotation snapshot")
	}
}

func TestRecordingAnnotationReusablePixelsMatchOriginalRaster(t *testing.T) {
	storage := make([]byte, 800*600*4)
	for _, bounds := range []PointRect{{0, 0, 640, 480}, {-100, -80, 90, 70}, {-20, 10, 320, 200}} {
		wantFrame := recordingFramePixels(bounds.W, bounds.H)
		gotFrame := recordingFramePixelsInto(storage, bounds.W, bounds.H)
		if !bytes.Equal(gotFrame, wantFrame) {
			t.Fatal("reused frame raster retains old pixels")
		}
		arrow := recordingArrow{bounds.X + 20, bounds.Y + bounds.H - 20, bounds.X + bounds.W - 20, bounds.Y + 20}
		wantArrow, err := draggedArrowPixels(bounds, arrow)
		if err != nil {
			t.Fatal(err)
		}
		gotArrow, err := draggedArrowPixelsInto(storage, bounds, arrow)
		if err != nil || !bytes.Equal(gotArrow, wantArrow) {
			t.Fatal("reused arrow raster changed pixels", err)
		}
		if &gotArrow[0] != &storage[0] || &gotFrame[0] != &storage[0] {
			t.Fatal("raster did not reuse supplied capacity")
		}
	}
}

func TestRecordingTimerPeriodBalancesSuccessAndFailure(t *testing.T) {
	for _, success := range []bool{true, false} {
		begins, ends := 0, 0
		period := recordingTimerPeriod{
			begin: func(ms uint32) uintptr {
				if ms != 1 {
					t.Fatal("animation timer must request one millisecond")
				}
				begins++
				if success {
					return 0
				}
				return 1
			},
			end: func(ms uint32) uintptr {
				if ms != 1 {
					t.Fatal("unbalanced timer period")
				}
				ends++
				return 0
			},
		}
		period.start()
		if success {
			period.start() // Already owned; must not acquire a second reference.
		}
		period.close()
		period.close()
		wantEnds := 0
		if success {
			wantEnds = 1
		}
		if begins != 1 || ends != wantEnds || period.active {
			t.Fatalf("success=%t begins=%d ends=%d active=%t", success, begins, ends, period.active)
		}
	}
}

func TestRecordingUnifiedCompositorMatchesSeparateSourceRasters(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	previous := recordingAnnotationState.Load()
	defer recordingAnnotationState.Store(previous)
	for _, kind := range []annotationKind{annotationFrame, annotationArrow} {
		t.Run(map[annotationKind]string{annotationFrame: "frame", annotationArrow: "arrow"}[kind], func(t *testing.T) {
			born := time.Unix(1700000000, 0)
			now := born.Add(150 * time.Millisecond)
			region := PointRect{-200, -100, 640, 480}
			annotation := recordingAnnotationSnapshot{Region: region, Bounds: PointRect{-100, -30, 172, 112}, Kind: kind, Born: born, Visible: true}
			annotation.Arrow = recordingArrow{-80, 60, 50, -5}
			recordingAnnotationState.Store(&annotation)
			var pulses [clickPoolSize]recordingClickPulse
			pulses[0] = recordingClickPulse{ID: 1, X: -40, Y: 30, Born: born}
			pulses[1] = recordingClickPulse{ID: 2, X: 35, Y: 40, Born: born, Strong: true}
			var published PointRect
			commits := 0
			b := &nativeClickBackend{submit: func(bounds PointRect, surface *rpDIB) error { commits++; published = bounds; return nil }}
			defer b.close()
			if err := b.compose(recordingClickPolicy{Region: region}, pulses, now); err != nil {
				t.Fatal(err)
			}
			if commits != 1 || b.window != 0 {
				t.Fatal("one frame must have one memory publication and no native test window")
			}
			expected := image.NewRGBA(image.Rect(0, 0, published.W, published.H))
			stamp := func(bounds PointRect, pixels []byte) {
				layer := image.NewRGBA(image.Rect(0, 0, bounds.W, bounds.H))
				for i := 0; i < len(pixels); i += 4 {
					layer.Pix[i], layer.Pix[i+1], layer.Pix[i+2], layer.Pix[i+3] = pixels[i+2], pixels[i+1], pixels[i], pixels[i+3]
				}
				draw.Draw(expected, image.Rect(bounds.X-published.X, bounds.Y-published.Y, bounds.X-published.X+bounds.W, bounds.Y-published.Y+bounds.H), layer, image.Point{}, draw.Over)
			}
			if kind == annotationFrame {
				stamp(annotation.Bounds, recordingFramePixels(annotation.Bounds.W, annotation.Bounds.H))
			} else {
				pixels, err := draggedArrowPixels(annotation.Bounds, annotation.Arrow)
				if err != nil {
					t.Fatal(err)
				}
				stamp(annotation.Bounds, pixels)
			}
			for _, p := range pulses {
				pixels := make([]byte, clickSurfaceSize*clickSurfaceSize*4)
				if renderRecordingClick(p, region, now, pixels) {
					stamp(PointRect{int(p.X) - clickSurfaceSize/2, int(p.Y) - clickSurfaceSize/2, clickSurfaceSize, clickSurfaceSize}, pixels)
				}
			}
			pixels := b.surface.pixels()
			for y := 0; y < published.H; y++ {
				for x := 0; x < published.W; x++ {
					i, j := (y*b.surface.w+x)*4, (y*published.W+x)*4
					for channel, expectedChannel := range []int{2, 1, 0, 3} {
						if math.Abs(float64(pixels[i+channel])-float64(expected.Pix[j+expectedChannel])) > 1 {
							t.Fatalf("visual changed kind=%d x=%d y=%d actual=%v expected RGBA=%v", kind, x, y, pixels[i:i+4], expected.Pix[j:j+4])
						}
					}
				}
			}
			bitmap := b.surface.bitmap
			for i := 0; i < 3; i++ {
				if err := b.compose(recordingClickPolicy{Region: region}, pulses, now); err != nil {
					t.Fatal(err)
				}
			}
			if commits != 4 || b.surface.bitmap != bitmap {
				t.Fatal("stable frame reallocated its surface or published more than once")
			}
			allocations := testing.AllocsPerRun(3, func() {
				if err := b.compose(recordingClickPolicy{Region: region}, pulses, now); err != nil {
					t.Fatal(err)
				}
			})
			if allocations != 0 {
				t.Fatalf("steady composite allocates %.0f objects per frame", allocations)
			}
		})
	}
}

func TestRecordingCompositorClearsPriorDamageAfterMoveAndExpire(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	previous := recordingAnnotationState.Load()
	defer recordingAnnotationState.Store(previous)
	born := time.Unix(1700000000, 0)
	region := PointRect{-300, -200, 1000, 800}
	annotation := recordingAnnotationSnapshot{Region: region, Bounds: PointRect{-180, -120, 640, 480}, Kind: annotationFrame, Born: born, Visible: true}
	recordingAnnotationState.Store(&annotation)
	var b nativeClickBackend
	b.submit = func(PointRect, *rpDIB) error { return nil }
	defer b.close()
	if err := b.compose(recordingClickPolicy{Region: region}, [clickPoolSize]recordingClickPulse{}, born); err != nil {
		t.Fatal(err)
	}
	var pulses [clickPoolSize]recordingClickPulse
	pulses[0] = recordingClickPulse{ID: 1, X: 300, Y: 200, Born: born.Add(3 * time.Second)}
	now := born.Add(3*time.Second + 150*time.Millisecond)
	if err := b.compose(recordingClickPolicy{Region: region}, pulses, now); err != nil {
		t.Fatal(err)
	}
	expected := make([]byte, clickSurfaceSize*clickSurfaceSize*4)
	renderRecordingClick(pulses[0], region, now, expected)
	pixels := b.surface.pixels()
	for y := 0; y < b.surface.h; y++ {
		for x := 0; x < b.surface.w; x++ {
			for c := 0; c < 4; c++ {
				want := byte(0)
				if x < clickSurfaceSize && y < clickSurfaceSize {
					want = expected[(y*clickSurfaceSize+x)*4+c]
				}
				if pixels[(y*b.surface.w+x)*4+c] != want {
					t.Fatal("expired annotation or old origin left compositor ghost pixels")
				}
			}
		}
	}
}

type fakeRecordingFrameBackend struct {
	*fakeClickBackend
	commits atomic.Uint64
}

func (b *fakeRecordingFrameBackend) compose(recordingClickPolicy, [clickPoolSize]recordingClickPulse, time.Time) error {
	b.sameThread()
	b.commits.Add(1)
	return nil
}

func TestRecordingFrameCompositorUsesOwnerTickAndBypassesPerSlotPaint(t *testing.T) {
	api, _, _ := fakeRecordingInputAPI()
	s := newRecordingClickSession(1, clickTestPolicy())
	n := &nativeRecordingInput{api: api, mouseOnly: true, gate: &s.gate}
	b := &fakeRecordingFrameBackend{fakeClickBackend: newFakeClickBackend()}
	go s.run(b, n)
	awaitClick(t, func() bool { return n.enabled.Load() })
	for i := 0; i < 32; i++ {
		n.bus.publish(clickTestEvent("left-down", uint32(i*2+1), 0, 0, time.Now()))
		n.bus.publish(clickTestEvent("left-up", uint32(i*2+2), 0, 0, time.Now()))
	}
	awaitClick(t, func() bool { return b.commits.Load() >= 2 })
	s.requestStop()
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
		t.Fatal("compositor owner did not drain")
	}
	if s.result.Error != "" || b.mismatch.Load() || b.paints.Load() != 0 || s.result.Frames != b.commits.Load() || s.result.Metrics.Transitions != 64 {
		t.Fatalf("one-owner batched frame protocol failed: %+v commits=%d slotPaints=%d", s.result, b.commits.Load(), b.paints.Load())
	}
	if recordingVisualFrameInterval != time.Second/60 {
		t.Fatal("preview and compositor cadence diverged")
	}
}
