//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"
)

func init() {
	// Reuse this test executable as a tiny ffprobe fixture. No visible window,
	// media recording or user clipboard is needed to check the actual child.
	if os.Getenv("CLIPREC_TEST_DURATION_CONSOLE") != "duration-child-v1" {
		return
	}
	hwnd, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetConsoleWindow").Call()
	if hwnd != 0 {
		fmt.Print("unexpected-console")
	} else {
		fmt.Print("1.25")
	}
	os.Exit(0)
}

func TestMediaDurationChildWithoutConsole(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLIPREC_TEST_DURATION_CONSOLE", "duration-child-v1")
	if got := mediaDuration(exe, "synthetic-input.mp4"); got != 1.25 {
		t.Fatalf("duration child allocated a console or returned invalid output: %v", got)
	}
}

func TestHiddenCommandPreservesProcessOptions(t *testing.T) {
	cmd := exec.Command("unused.exe")
	attr := &syscall.SysProcAttr{CreationFlags: 0x200}
	cmd.SysProcAttr = attr
	hideCommandWindow(cmd)
	if cmd.SysProcAttr != attr || attr.CreationFlags != 0x08000200 || !attr.HideWindow {
		t.Fatal("hiding a child must preserve its process attributes and existing flags")
	}
}
