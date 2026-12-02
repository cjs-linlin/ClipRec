//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRecordingReservationPreservesExistingVideoAndSidecar(t *testing.T) {
	for _, existingSidecar := range []bool{false, true} {
		video := filepath.Join(t.TempDir(), "owned.mp4")
		existing := video
		if existingSidecar {
			existing = ZoomSidecarPath(video)
		}
		if err := os.WriteFile(existing, []byte("personal recording"), 0600); err != nil {
			t.Fatal(err)
		}
		if reserveRecordingFiles(video) == nil {
			t.Fatal("reservation overwrote an existing file")
		}
		content, err := os.ReadFile(existing)
		if err != nil || string(content) != "personal recording" {
			t.Fatal("reservation damaged an existing file")
		}
		if existingSidecar {
			if _, err := os.Stat(video); !os.IsNotExist(err) {
				t.Fatalf("failed reservation leaked video placeholder: %v", err)
			}
		}
	}
}
