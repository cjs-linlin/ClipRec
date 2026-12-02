//go:build windows && amd64

package main

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// Explicitly opt-in, reusable only under a separate current authorization.
// Root owns the one-shot authorization. All ordinary test runs skip this test.
func TestRecordingAudioAuthorizedFiveSecondLive(t *testing.T) {
	if os.Getenv("CLIPREC_AUTHORIZED_AUDIO_LIVE") != "1" {
		t.Skip("requires explicit current one-shot live-audio authorization")
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var sources []*recordingAudioCapture
	defer func() {
		cancel()
		for _, a := range sources {
			a.requestStop()
		}
		for _, a := range sources {
			<-a.done
			if a.owned {
				if err := os.Remove(a.path); err != nil && !os.IsNotExist(err) {
					t.Errorf("live audio cleanup: %v", err)
				}
			}
		}
	}()
	type ready struct {
		a   *recordingAudioCapture
		err error
	}
	results := make(chan ready, 2)
	started := time.Now()
	for _, kind := range []recordingAudioSource{recordingAudioSystem, recordingAudioMicrophone} {
		go func(kind recordingAudioSource) {
			a, err := startRecordingAudioSource(ctx, filepath.Join(dir, kind.kind()+".raw"), kind)
			results <- ready{a, err}
		}(kind)
	}
	var startErr error
	for i := 0; i < 2; i++ {
		r := <-results
		if r.a != nil {
			sources = append(sources, r.a)
		}
		if r.err != nil {
			startErr = r.err
		}
	}
	if startErr != nil {
		t.Fatal(startErr)
	}
	// One short, quiet PCM tone through the normal default playback device.
	// PlaySound is synchronous; KeepAlive retains the in-memory WAV until done.
	wave := recordingAudioQuietTestWave()
	play := syscall.NewLazyDLL("winmm.dll").NewProc("PlaySoundW")
	r, _, _ := play.Call(uintptr(unsafe.Pointer(&wave[0])), 0, 0x0004|0x0002|0x0010)
	runtime.KeepAlive(wave)
	if r == 0 {
		t.Fatal("authorized short test tone could not play")
	}
	if remaining := 5*time.Second - time.Since(started); remaining > 0 {
		timer := time.NewTimer(remaining)
		<-timer.C
	}
	for _, a := range sources {
		a.requestStop()
	}
	for _, a := range sources {
		<-a.done
		t.Logf("source=%s endpoint=%s format=%+v packets=%d frames=%d silentFrames=%d nonzeroSamples=%d peak=%.8f rms=%.8f", a.source.kind(), a.endpointID, a.format, a.stats.Packets, a.stats.Frames, a.stats.SilentFrames, a.stats.NonzeroSamples, a.stats.Peak, a.stats.rms())
		if a.err != nil && !errors.Is(a.err, context.DeadlineExceeded) {
			t.Errorf("%s: %v", a.source.kind(), a.err)
		}
		if a.stats.Packets == 0 {
			t.Errorf("%s delivered no packets", a.source.kind())
		}
		if a.source == recordingAudioSystem && a.stats.NonzeroSamples == 0 {
			t.Error("system source did not contain the authorized test tone")
		}
	}
}

func recordingAudioQuietTestWave() []byte {
	const rate = 48000
	const frames = rate * 3 / 4
	b := make([]byte, 44+frames*2)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], rate)
	binary.LittleEndian.PutUint32(b[28:], rate*2)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], frames*2)
	for i := 0; i < frames; i++ {
		fade := math.Min(1, math.Min(float64(i)/480, float64(frames-1-i)/480))
		v := int16(.035 * 32767 * fade * math.Sin(2*math.Pi*220*float64(i)/rate))
		binary.LittleEndian.PutUint16(b[44+i*2:], uint16(v))
	}
	return b
}
