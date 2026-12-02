//go:build windows

package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestMediaCommandsNeverCreateAConsole(t *testing.T) {
	cmd := exec.Command("unused")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000400, AdditionalInheritedHandles: []syscall.Handle{42}}
	hideCommandWindow(cmd)
	if !cmd.SysProcAttr.HideWindow || cmd.SysProcAttr.CreationFlags != 0x08000400 || len(cmd.SysProcAttr.AdditionalInheritedHandles) != 1 {
		t.Fatal("no-window settings lost flags or guardian handles")
	}
}

func TestRecordingWindowsDecoderCompatibility(t *testing.T) {
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	dir := recordingJoinTestDir(t)
	video := filepath.Join(dir, "compatible.mp4")
	args := []string{"-v", "error", "-nostdin", "-y", "-f", "lavfi", "-i", "testsrc2=s=320x180:r=30:d=2.2", "-an"}
	args = append(args, recordingVideoCompatibilityArgs()...)
	recordingJoinMediaCommand(t, ff, append(args, video)...)
	data := recordingJoinMediaCommand(t, probe, "-v", "error", "-select_streams", "v:0", "-show_streams", "-show_frames", "-show_entries", "stream=profile,pix_fmt,has_b_frames:frame=key_frame", "-of", "json", video)
	var result struct {
		Streams []struct {
			Profile string
			Pixel   string `json:"pix_fmt"`
			BFrames int    `json:"has_b_frames"`
		}
		Frames []struct {
			Key int `json:"key_frame"`
		}
	}
	if err := json.Unmarshal(data, &result); err != nil || len(result.Streams) != 1 || len(result.Frames) != 66 {
		t.Fatalf("unexpected media: %s %v", data, err)
	}
	s := result.Streams[0]
	if s.BFrames != 0 || s.Pixel != "yuv420p" || (s.Profile != "Main" && !strings.Contains(s.Profile, "Baseline")) {
		t.Fatalf("incompatible Windows playback stream: %+v", s)
	}
	lastKey := -1
	for i, frame := range result.Frames {
		if i == 0 && frame.Key != 1 {
			t.Fatal("first frame must be independently decodable")
		}
		if frame.Key == 1 {
			if lastKey >= 0 && i-lastKey > 30 {
				t.Fatal("keyframe interval exceeded 1 second")
			}
			lastKey = i
		}
	}
	mp4, _ := os.ReadFile(video)
	moov, mdat := -1, -1
	for offset := 0; offset+8 <= len(mp4); {
		n := int(binary.BigEndian.Uint32(mp4[offset : offset+4]))
		kind := string(mp4[offset+4 : offset+8])
		if kind == "moov" {
			moov = offset
		}
		if kind == "mdat" {
			mdat = offset
		}
		if n < 8 || offset+n > len(mp4) {
			break
		}
		offset += n
	}
	if moov < 0 || mdat < 0 || moov > mdat {
		t.Fatal("MP4 is missing faststart moov before mdat")
	}
	// Starting a fresh decoder twice must produce the identical clean first frame.
	decode := func() []byte {
		return recordingJoinMediaCommand(t, ff, "-v", "error", "-nostdin", "-i", video, "-frames:v", "1", "-f", "rawvideo", "-pix_fmt", "rgb24", "-")
	}
	first := decode()
	if len(first) != 320*180*3 || !bytes.Equal(first, decode()) {
		t.Fatal("first decode is unstable")
	}
}
