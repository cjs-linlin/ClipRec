//go:build windows

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestFoundationOfflinePTSAndMarkerPipeline(t *testing.T) {
	ffmpeg, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	if ffmpeg == "" || probe == "" {
		t.Fatal("local offline FFmpeg/ffprobe are required")
	}
	dir := t.TempDir()
	video, logPath := filepath.Join(dir, "pts.mp4"), filepath.Join(dir, "pts.log")
	input := "color=c=0xf014dc:s=180x120:r=30:d=0.2[a];color=c=0x14dce6:s=180x120:r=30:d=0.2[b];[a][b]concat=n=2:v=1:a=0,settb=AVTB,setpts=PTS+1700000000/TB"
	cmd := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "info", "-debug_ts", "-nostdin", "-f", "lavfi", "-i", input,
		"-an", "-c:v", "libx264", "-preset", "ultrafast", "-bf", "0", "-pix_fmt", "yuv420p", "-fps_mode", "passthrough", video)
	hideCommandWindow(cmd)
	var log bytes.Buffer
	cmd.Stderr = &log
	if err := cmd.Run(); err != nil {
		t.Fatalf("offline fixture: %v\n%s", err, log.String())
	}
	if err := os.WriteFile(logPath, log.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	p, e, inputOK, encoderOK, err := readFoundationPTS(logPath)
	if err != nil || !inputOK || !encoderOK || p.Ticks != 1700000000000000 || p.Den != 1000000 {
		t.Fatalf("first PTS: %+v %+v %v %v %v", p, e, inputOK, encoderOK, err)
	}
	frames, err := foundationProbeFrames(probe, video)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := foundationProbeGeometry(probe, video, PointRect{W: 180, H: 120}); err != nil {
		t.Fatal(err)
	}
	if _, err := foundationProbeGeometry(probe, video, PointRect{W: 360, H: 240}); err == nil {
		t.Fatal("wrong physical dimensions accepted")
	}
	pixels, err := foundationProbePixels(ffmpeg, video, 90, 60)
	if err != nil {
		t.Fatal(err)
	}
	if len(pixels) != len(frames)*3 || foundationColorIndex(pixels, false) != 0 || foundationColorIndex(pixels, true) < 1 {
		t.Fatal("decoded pixel/PTS association failed")
	}
	index := foundationColorIndex(pixels, true)
	if frames[index] < .15 || frames[index] > .25 {
		t.Fatalf("color transition PTS %v", frames[index])
	}
	clock := newRecordingClock(time.Unix(1700000000, 0), p, e, frames[0])
	if clock.reason != "" {
		t.Fatal(clock.reason)
	}
}

func TestFoundationFirstPacketCannotBeReplacedByLaterEvidence(t *testing.T) {
	for _, fixture := range []string{
		"[vist#0:0/bmp @ a] demuxer -> ist_index:0:0 type:video pkt_pts:NOPTS\n[vist#0:0/bmp @ a] demuxer -> ist_index:0:0 type:video pkt_pts:1700000000000000\n",
		"[vost#0:0/libx264 @ a] encoder <- type:video frame_pts:NOPTS time_base:1/30\n[vost#0:0/libx264 @ a] encoder <- type:video frame_pts:0 time_base:1/30\n",
	} {
		path := filepath.Join(t.TempDir(), "first-invalid.log")
		if err := os.WriteFile(path, []byte(fixture), 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, _, _, err := readFoundationPTS(path); err == nil {
			t.Fatal("later evidence replaced a missing first frame")
		}
	}
}
