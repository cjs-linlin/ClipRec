package main

import (
	"image"
	"image/color"
	"testing"
)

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

func TestEmbeddedArrowHasValidPremultipliedAlpha(t *testing.T) {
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
