//go:build windows && amd64

package main

import (
	"runtime"
	"testing"
)

func TestRecordingAudioReadOnlyNativeFormat(t *testing.T) {
	f, err := probeRecordingAudioFormat()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Initialized loopback without Start or packet reads: %+v raw=%s", f, f.rawName())
}

func TestRecordingAudioReadOnlyMicrophoneFormat(t *testing.T) {
	f, err := probeRecordingAudioFormat(recordingAudioMicrophone)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Initialized default microphone without Start or packet reads: %+v raw=%s", f, f.rawName())
}

func TestRecordingAudioNativeFormatGCPressure(t *testing.T) {
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-done:
				return
			default:
				runtime.GC()
			}
		}
	}()
	defer func() { close(done); <-stopped }()
	for i := 0; i < 8; i++ {
		f, err := probeRecordingAudioFormat()
		if err != nil {
			t.Fatal(err)
		}
		if f.Rate <= 0 || f.BlockAlign <= 0 {
			t.Fatal(f)
		}
	}
}
