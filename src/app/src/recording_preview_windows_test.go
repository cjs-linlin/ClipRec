//go:build windows

package main

import (
	"reflect"
	"runtime"
	"testing"
	"unsafe"
)

func TestRecordingPreviewNativeABIAndNumericGuardian(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 || unsafe.Sizeof(rpHeader{}) != 40 || unsafe.Sizeof(rpBitmap{}) != 32 || unsafe.Sizeof(rpCursorInfo{}) != 24 || unsafe.Sizeof(rpIconInfo{}) != 32 || unsafe.Sizeof(rpShared{}) != 72 {
		t.Fatal("preview Win32 x64 layout mismatch")
	}
	typeOf := reflect.TypeOf(rpShared{})
	for i := 0; i < typeOf.NumField(); i++ {
		f := typeOf.Field(i)
		if (f.Type.Kind() != reflect.Uint64 && f.Type.Kind() != reflect.Int64) || f.Offset%8 != 0 {
			t.Fatal("guardian mapping contains non-numeric/unaligned field", f.Name)
		}
	}
}

// Only synthetic in-memory DIBs. Never calls native.open/step, GetDC(0),
// GetCursorInfo, Mag APIs, guard process creation, or any window/input API.
func TestRecordingPreviewMemoryRasterScalesAndCropsOnce(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var raw, out rpDIB
	defer raw.close()
	defer out.close()
	if e := raw.create(8, 8); e != nil {
		t.Fatal(e)
	}
	if e := out.create(8, 8); e != nil {
		t.Fatal(e)
	}
	rpG("GdiFlush")
	p := raw.pixels()
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			i := (y*8 + x) * 4
			b, g := byte(20), byte(40)
			if x >= 4 {
				b = 200
			}
			if y >= 4 {
				g = 220
			}
			p[i], p[i+1], p[i+2], p[i+3] = b, g, 60, 255
		}
	}
	rpG("SetStretchBltMode", out.dc, 3)
	if rpG("StretchBlt", out.dc, rpSigned(-1), rpSigned(-1), 12, 12, raw.dc, 0, 0, 8, 8, 0x00cc0020) == 0 || rpG("GdiFlush") == 0 {
		t.Fatal("own-memory viewport raster failed")
	}
	q := out.pixels()
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			b, g := byte(20), byte(40)
			if x >= 5 {
				b = 200
			}
			if y >= 5 {
				g = 220
			}
			i := (y*8 + x) * 4
			if q[i] != b || q[i+1] != g || q[i+2] != 60 {
				t.Fatalf("single scale/crop mismatch at %d,%d: %v", x, y, q[i:i+3])
			}
		}
	}
}
