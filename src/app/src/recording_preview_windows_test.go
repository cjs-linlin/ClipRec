//go:build windows

package main

import (
	"reflect"
	"runtime"
	"testing"
	"unsafe"
)

func TestRecordingPointerNativeCanvasHotspotAndF2Geometry(t *testing.T) {
	// Creates only an owned cursor resource and DIB. Never installs a cursor,
	// changes global cursor state, creates a desktop window or sends input.
	handle := createRecordingPointer()
	if handle == 0 {
		t.Fatal("custom cursor resource could not be created")
	}
	defer rpU("DestroyCursor", handle)
	var info rpIconInfo
	if rpU("GetIconInfo", handle, uintptr(unsafe.Pointer(&info))) == 0 {
		t.Fatal("GetIconInfo")
	}
	defer rpG("DeleteObject", info.Mask)
	defer rpG("DeleteObject", info.Color)
	w, h := sysMetric(11), sysMetric(12)
	var bitmap rpBitmap
	if rpG("GetObjectW", info.Color, unsafe.Sizeof(bitmap), uintptr(unsafe.Pointer(&bitmap))) == 0 {
		t.Fatal("cursor bitmap")
	}
	_, x, y := recordingPointerPixels(w, h)
	if int(bitmap.Width) != w || int(bitmap.Height) != h || int(info.HotX) != x || int(info.HotY) != y || !recordingCursorGeometryAligned(w, h, x, y, w, h) {
		t.Fatal("desktop and F2 cursor canvas/hotspot differ")
	}
	if recordingCursorGeometryAligned(w+12, h, x, y, w, h) || recordingCursorGeometryAligned(w, h, w, y, w, h) {
		t.Fatal("unsafe resampling or hotspot accepted")
	}
	var normal, explicit rpDIB
	defer normal.close()
	defer explicit.close()
	if normal.create(w, h) != nil || explicit.create(w, h) != nil {
		t.Fatal("own-memory DIB")
	}
	if rpU("DrawIcon", normal.dc, 0, 0, handle) == 0 || rpU("DrawIconEx", explicit.dc, 0, 0, handle, uintptr(w), uintptr(h), 0, 0, 3) == 0 || rpG("GdiFlush") == 0 {
		t.Fatal("own-memory cursor rendering")
	}
	if !reflect.DeepEqual(normal.pixels(), explicit.pixels()) {
		t.Fatal("gdigrab default DrawIcon differs from explicit F2 cursor image")
	}
}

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
