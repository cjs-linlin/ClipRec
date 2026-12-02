package main

import (
	"fmt"
	"image"
	"math"
)

const recordingFramePadding = 6

type recordingVectorPoint struct{ x, y float64 }

func recordingSegmentDistance(x, y float64, a, b recordingVectorPoint) float64 {
	dx, dy := b.x-a.x, b.y-a.y
	t := math.Max(0, math.Min(1, ((x-a.x)*dx+(y-a.y)*dy)/(dx*dx+dy*dy)))
	return math.Hypot(x-a.x-t*dx, y-a.y-t*dy)
}

// Source-over in premultiplied BGRA. Both DIBs and UpdateLayeredWindow use
// this representation; scaling opacity must never multiply alpha twice.
func recordingPixelOver(pixels []byte, i int, r, g, b, opacity float64) {
	a := math.Max(0, math.Min(1, opacity))
	keep := 1 - a
	pixels[i] = byte(math.Round(b*a + float64(pixels[i])*keep))
	pixels[i+1] = byte(math.Round(g*a + float64(pixels[i+1])*keep))
	pixels[i+2] = byte(math.Round(r*a + float64(pixels[i+2])*keep))
	pixels[i+3] = byte(math.Round(255*a + float64(pixels[i+3])*keep))
}

func recordingCoverage(distance float64) float64 {
	return math.Max(0, math.Min(1, .5-distance))
}

func arrowPixels(width, height int) ([]byte, error) {
	if width <= 0 || height <= 0 || width > 4096 || height > 4096 {
		return nil, fmt.Errorf("箭头像素尺寸无效")
	}
	pixels := make([]byte, width*height*4)
	scale := float64(min(width, height)) / 96
	a := recordingVectorPoint{float64(width) * .22, float64(height) * .77}
	b := recordingVectorPoint{float64(width) * .76, float64(height) * .23}
	c := recordingVectorPoint{float64(width) * .43, b.y}
	d := recordingVectorPoint{b.x, float64(height) * .56}
	distance := func(x, y float64) float64 {
		return math.Min(recordingSegmentDistance(x, y, a, b), math.Min(recordingSegmentDistance(x, y, c, b), recordingSegmentDistance(x, y, b, d))) - 3.2*scale
	}
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			px, py := float64(x)+.5, float64(y)+.5
			i := (y*width + x) * 4
			shadow := math.Max(0, distance(px, py-2*scale))
			if shadow < 9*scale {
				recordingPixelOver(pixels, i, 0, 0, 0, .22*math.Exp(-shadow*shadow/(10*scale*scale)))
			}
			recordingPixelOver(pixels, i, 239, 68, 68, recordingCoverage(distance(px, py)))
		}
	}
	return pixels, nil
}

// The logical rectangle lies six pixels inside the native layer. The caller
// expands its bounds by recordingFramePadding, keeping the stroke on the exact
// drag rectangle while leaving room for the shadow. Interior pixels stay zero.
func recordingFramePixels(width, height int) []byte {
	if width <= 2*recordingFramePadding || height <= 2*recordingFramePadding || width > 32768 || height > 32768 || int64(width)*int64(height) > 64000000 {
		return nil
	}
	pixels := make([]byte, width*height*4)
	cx, cy := float64(width)/2, float64(height)/2
	hx, hy := cx-recordingFramePadding, cy-recordingFramePadding
	radius := math.Min(8, math.Min(hx, hy))
	distance := func(x, y float64) float64 {
		qx, qy := math.Abs(x-cx)-(hx-radius), math.Abs(y-cy)-(hy-radius)
		return math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - radius
	}
	const reach = recordingFramePadding + 12
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			// Most of a large frame is transparent: skip each interior span,
			// rather than evaluating sqrt/exp at every video-sized pixel.
			if y >= reach && y < height-reach && x == reach && width > 2*reach {
				x = width - reach
			}
			px, py := float64(x)+.5, float64(y)+.5
			i := (y*width + x) * 4
			shadow := math.Abs(distance(px, py-1.5)) - 1.75
			if shadow < 4 {
				s := math.Max(0, shadow)
				recordingPixelOver(pixels, i, 0, 0, 0, .20*math.Exp(-s*s/4))
			}
			recordingPixelOver(pixels, i, 239, 68, 68, recordingCoverage(math.Abs(distance(px, py))-1.75))
		}
	}
	return pixels
}

// The canvas always retains Win32's default cursor dimensions. Enlarging the
// visible vector inside that canvas avoids DrawIcon's default-size resampling
// and makes its integer hotspot identical in gdigrab and the live F2 preview.
func recordingPointerPixels(width, height int) ([]byte, int, int) {
	if width < 16 || height < 16 || width > 512 || height > 512 {
		return nil, 0, 0
	}
	sx, sy := float64(width)/32, float64(height)/32
	hotX, hotY := int(math.Round(4*sx)), int(math.Round(2*sy))
	polygon := []recordingVectorPoint{{float64(hotX), float64(hotY)}, {4 * sx, 25 * sy}, {10 * sx, 20 * sy}, {15 * sx, 29 * sy}, {20 * sx, 26 * sy}, {15 * sx, 18 * sy}, {25 * sx, 18 * sy}}
	distance := func(x, y float64) float64 {
		inside, closest := false, math.MaxFloat64
		for i, a := range polygon {
			b := polygon[(i+1)%len(polygon)]
			closest = math.Min(closest, recordingSegmentDistance(x, y, a, b))
			if (a.y > y) != (b.y > y) && x < (b.x-a.x)*(y-a.y)/(b.y-a.y)+a.x {
				inside = !inside
			}
		}
		if inside {
			return -closest
		}
		return closest
	}
	stroke := 2 * math.Min(sx, sy)
	pixels := make([]byte, width*height*4)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			px, py := float64(x)+.5, float64(y)+.5
			i := (y*width + x) * 4
			shadow := math.Max(0, distance(px, py-1.2*sy))
			if shadow < 4*sy {
				recordingPixelOver(pixels, i, 0, 0, 0, .22*math.Exp(-shadow*shadow/(3*sy*sy)))
			}
			d := distance(px, py)
			recordingPixelOver(pixels, i, 255, 255, 255, recordingCoverage(d))
			recordingPixelOver(pixels, i, 0, 0, 0, recordingCoverage(d+stroke))
		}
	}
	return pixels, hotX, hotY
}

// Color.RGBA already returns premultiplied channels, including for NRGBA PNGs.
// Interpolate those channels together with alpha and never premultiply twice.
// UpdateLayeredWindow expects a top-down, 32-bit premultiplied BGRA surface.
func premultipliedBGRA(source image.Image, width, height int) []byte {
	if width <= 0 || height <= 0 {
		return nil
	}
	b := source.Bounds()
	if b.Empty() {
		return nil
	}
	pixels := make([]byte, width*height*4)
	for y := 0; y < height; y++ {
		sy := math.Max(0, (float64(y)+0.5)*float64(b.Dy())/float64(height)-0.5)
		y0 := int(sy)
		fy := sy - float64(y0)
		for x := 0; x < width; x++ {
			sx := math.Max(0, (float64(x)+0.5)*float64(b.Dx())/float64(width)-0.5)
			x0 := int(sx)
			fx := sx - float64(x0)
			var channels [4]float64
			for dy := 0; dy < 2; dy++ {
				for dx := 0; dx < 2; dx++ {
					weightX, weightY := 1-fx, 1-fy
					if dx != 0 {
						weightX = fx
					}
					if dy != 0 {
						weightY = fy
					}
					r, g, blue, a := source.At(b.Min.X+min(x0+dx, b.Dx()-1), b.Min.Y+min(y0+dy, b.Dy()-1)).RGBA()
					for i, value := range [4]uint32{blue, g, r, a} {
						channels[i] += float64(value) / 257 * weightX * weightY
					}
				}
			}
			offset := (y*width + x) * 4
			for i, value := range channels {
				pixels[offset+i] = byte(math.Round(value))
			}
		}
	}
	return pixels
}
