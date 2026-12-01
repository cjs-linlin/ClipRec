package main

import (
	"bytes"
	_ "embed"
	"image"
	"image/png"
	"math"
)

//go:embed assets/annotation-arrow.png
var annotationArrowPNG []byte

func arrowPixels(width, height int) ([]byte, error) {
	source, err := png.Decode(bytes.NewReader(annotationArrowPNG))
	if err != nil {
		return nil, err
	}
	return premultipliedBGRA(source, width, height), nil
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
