package main

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDraggedArrowRasterFollowsEndpointInEveryDirection(t *testing.T) {
	for _, delta := range [][2]int{{100, 0}, {-100, 0}, {0, 100}, {0, -100}, {80, 80}, {-80, 80}, {80, -80}, {-80, -80}} {
		line := recordingArrow{-700, 100, -700 + delta[0], 100 + delta[1]}
		bounds := line.bounds()
		pixels, err := draggedArrowPixels(bounds, line)
		if err != nil {
			t.Fatal(err)
		}
		nearStart, nearEnd := 0, 0
		for y := 0; y < bounds.H; y++ {
			for x := 0; x < bounds.W; x++ {
				i := (y*bounds.W + x) * 4
				a := pixels[i+3]
				if pixels[i] > a || pixels[i+1] > a || pixels[i+2] > a {
					t.Fatal("arrow not premultiplied")
				}
				if a < 127 || int(pixels[i+2]) < 2*int(pixels[i+1]) {
					continue
				}
				px, py := float64(bounds.X+x)+.5, float64(bounds.Y+y)+.5
				d0, d1 := math.Hypot(px-float64(line.X1), py-float64(line.Y1)), math.Hypot(px-float64(line.X2), py-float64(line.Y2))
				if d0 >= 7 && d0 <= 25 {
					nearStart++
				}
				if d1 >= 7 && d1 <= 25 {
					nearEnd++
				}
			}
		}
		if nearEnd*10 < nearStart*13 {
			t.Fatalf("head does not follow drag end %v: start=%d end=%d", delta, nearStart, nearEnd)
		}
	}
}

func TestPNGConversionPremultipliesExactlyOnce(t *testing.T) {
	nonPremultiplied := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	nonPremultiplied.SetNRGBA(0, 0, color.NRGBA{200, 100, 50, 128})
	nonPremultiplied.SetNRGBA(1, 0, color.NRGBA{255, 255, 255, 0})
	got := premultipliedBGRA(nonPremultiplied, 2, 1)
	want := []byte{25, 50, 100, 128, 0, 0, 0, 0}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("BGRA = %v, want %v", got, want)
		}
	}
	alreadyPremultiplied := image.NewRGBA(image.Rect(0, 0, 1, 1))
	alreadyPremultiplied.SetRGBA(0, 0, color.RGBA{80, 20, 5, 128})
	got = premultipliedBGRA(alreadyPremultiplied, 1, 1)
	if got[0] != 5 || got[1] != 20 || got[2] != 80 || got[3] != 128 {
		t.Fatalf("double-premultiplied RGBA: %v", got)
	}
}

func TestTransparentColorDoesNotBleedDuringResize(t *testing.T) {
	source := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	source.SetNRGBA(0, 0, color.NRGBA{255, 0, 0, 255})
	source.SetNRGBA(1, 0, color.NRGBA{0, 0, 255, 0})
	got := premultipliedBGRA(source, 1, 1)
	if got[0] != 0 || got[1] != 0 || got[2] != 128 || got[3] != 128 {
		t.Fatalf("transparent edge bleed: %v", got)
	}
}

func TestVectorArrowHasValidPremultipliedAlpha(t *testing.T) {
	pixels, err := arrowPixels(96, 96)
	if err != nil {
		t.Fatal(err)
	}
	if len(pixels) != 96*96*4 {
		t.Fatal("unexpected arrow size")
	}
	transparent, visible, partial := 0, 0, 0
	for i := 0; i < len(pixels); i += 4 {
		a := pixels[i+3]
		if pixels[i] > a || pixels[i+1] > a || pixels[i+2] > a {
			t.Fatal("non-premultiplied pixel")
		}
		if a == 0 {
			transparent++
		} else {
			visible++
		}
		if a > 0 && a < 255 {
			partial++
		}
	}
	if transparent == 0 || visible == 0 || partial == 0 {
		t.Fatalf("invalid alpha coverage: transparent=%d visible=%d partial=%d", transparent, visible, partial)
	}
}

func TestAnnotationVectorsAreRedAndFrameInteriorIsTransparent(t *testing.T) {
	arrow, err := arrowPixels(96, 96)
	if err != nil {
		t.Fatal(err)
	}
	frame := recordingFramePixels(172, 112)
	for name, pixels := range map[string][]byte{"arrow": arrow, "frame": frame} {
		red, shadow := 0, 0
		for i := 0; i < len(pixels); i += 4 {
			b, g, r, a := pixels[i], pixels[i+1], pixels[i+2], pixels[i+3]
			if b > a || g > a || r > a {
				t.Fatalf("%s has non-premultiplied alpha", name)
			}
			if r == 239 && g == 68 && b == 68 && a == 255 {
				red++
			}
			if r == 0 && g == 0 && b == 0 && a > 0 && a < 255 {
				shadow++
			}
		}
		if red < 30 || shadow < 30 {
			t.Fatalf("%s red=%d shadow=%d", name, red, shadow)
		}
	}
	for y := 30; y < 82; y++ {
		for x := 30; x < 142; x++ {
			if frame[(y*172+x)*4+3] != 0 {
				t.Fatal("red frame filled or shadowed the transparent center")
			}
		}
	}
	if _, err := arrowPixels(0, 96); err == nil || recordingFramePixels(8, 8) != nil {
		t.Fatal("invalid annotation dimensions accepted")
	}
}

func TestRecordingPointerKeepsNativeCanvasAndExactVisibleHotspot(t *testing.T) {
	for _, size := range []int{32, 48, 64, 96} {
		pixels, x, y := recordingPointerPixels(size, size)
		if len(pixels) != size*size*4 || x < 0 || y < 0 || x >= size || y >= size {
			t.Fatalf("invalid native pointer geometry for %dpx", size)
		}
		if pixels[(y*size+x)*4+3] == 0 {
			t.Fatalf("%dpx pointer hotspot is outside the visible tip", size)
		}
		black, white, soft := 0, 0, 0
		for i := 0; i < len(pixels); i += 4 {
			b, g, r, a := pixels[i], pixels[i+1], pixels[i+2], pixels[i+3]
			if b > a || g > a || r > a || b != g || g != r {
				t.Fatal("pointer must be premultiplied monochrome")
			}
			if r == 0 && a == 255 {
				black++
			}
			if r == 255 && a == 255 {
				white++
			}
			if a > 0 && a < 128 && r == 0 {
				soft++
			}
		}
		if black < 8 || white < 8 || soft < 8 {
			t.Fatalf("%dpx pointer lost fill/outline/shadow: %d/%d/%d", size, black, white, soft)
		}
	}
	if p, _, _ := recordingPointerPixels(0, 32); p != nil {
		t.Fatal("invalid cursor canvas accepted")
	}
}

// Optional image of the actual production rasters, composited against both
// backgrounds in memory. This never creates a window or changes the cursor.
// Columns: native 32px pointer, arrow, frame, single click, double click.
func TestRecordingVisualSheetOptional(t *testing.T) {
	dir := os.Getenv("CLIPREC_G4_RENDER_DIR")
	if dir == "" {
		t.Skip("optional production-raster image")
	}
	sheet := image.NewRGBA(image.Rect(0, 0, 700, 300))
	for row, background := range []color.RGBA{{248, 248, 250, 255}, {36, 40, 47, 255}} {
		draw.Draw(sheet, image.Rect(0, row*150, 700, (row+1)*150), image.NewUniform(background), image.Point{}, draw.Src)
		blit := func(pixels []byte, width, height, x, y int) {
			img := image.NewRGBA(image.Rect(0, 0, width, height))
			for i := 0; i < len(pixels); i += 4 {
				img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = pixels[i+2], pixels[i+1], pixels[i], pixels[i+3]
			}
			draw.Draw(sheet, image.Rect(x, row*150+y, x+width, row*150+y+height), img, image.Point{}, draw.Over)
		}
		pointer, _, _ := recordingPointerPixels(32, 32)
		blit(pointer, 32, 32, 32, 58)
		arrow, err := arrowPixels(96, 96)
		if err != nil {
			t.Fatal(err)
		}
		blit(arrow, 96, 96, 105, 27)
		blit(recordingFramePixels(172, 96), 172, 96, 238, 27)
		at := time.Unix(1, 0)
		for i, strong := range []bool{false, true} {
			pixels := make([]byte, clickSurfaceSize*clickSurfaceSize*4)
			pulse := recordingClickPulse{ID: 1, Born: at, Strong: strong}
			age := 50 * time.Millisecond
			if strong {
				age = 80 * time.Millisecond
			}
			if !renderRecordingClick(pulse, PointRect{-100, -100, 200, 200}, at.Add(age), pixels) {
				t.Fatal("click production raster unavailable")
			}
			blit(pixels, clickSurfaceSize, clickSurfaceSize, 452+i*120, 27)
		}
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "visuals.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	err = png.Encode(f, sheet)
	closeErr := f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	t.Log(path)
}
