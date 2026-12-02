//go:build windows

package main

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func clickRasterImage(p recordingClickPulse, at time.Time) *image.RGBA {
	pixels := make([]byte, clickSurfaceSize*clickSurfaceSize*4)
	renderRecordingClick(p, PointRect{0, 0, 160, 120}, at, pixels)
	layer := image.NewRGBA(image.Rect(0, 0, clickSurfaceSize, clickSurfaceSize))
	for i := 0; i < len(pixels); i += 4 {
		layer.Pix[i], layer.Pix[i+1], layer.Pix[i+2], layer.Pix[i+3] = pixels[i+2], pixels[i+1], pixels[i], pixels[i+3]
	}
	output := image.NewRGBA(image.Rect(0, 0, 160, 120))
	draw.Draw(output, output.Bounds(), image.NewUniform(color.RGBA{20, 25, 30, 255}), image.Point{}, draw.Src)
	draw.Draw(output, image.Rect(32, 12, 128, 108), layer, image.Point{}, draw.Over)
	return output
}
func TestClickOfflineAnimationMedia(t *testing.T) {
	ffmpeg, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	if ffmpeg == "" || probe == "" {
		t.Fatal("offline FFmpeg/ffprobe required")
	}
	artifact := os.Getenv("CLIPREC_CLICK_ARTIFACT_DIR")
	if artifact != "" {
		if err := os.MkdirAll(artifact, 0755); err != nil {
			t.Fatal(err)
		}
	}
	strip := image.NewRGBA(image.Rect(0, 0, 160*6, 120*2))
	born := time.Unix(1700000000, 0)
	for variant, strong := range []bool{false, true} {
		dir := t.TempDir()
		p := recordingClickPulse{ID: 1, X: 80, Y: 60, Born: born, Strong: strong}
		for frame := 0; frame < 30; frame++ {
			file, err := os.Create(filepath.Join(dir, fmt.Sprintf("frame-%03d.png", frame)))
			if err != nil {
				t.Fatal(err)
			}
			err = png.Encode(file, clickRasterImage(p, born.Add(time.Duration(frame)*time.Second/60)))
			file.Close()
			if err != nil {
				t.Fatal(err)
			}
		}
		video := filepath.Join(dir, "feedback.mp4")
		cmd := exec.Command(ffmpeg, "-v", "error", "-nostdin", "-framerate", "60", "-i", filepath.Join(dir, "frame-%03d.png"),
			"-c:v", "libx264", "-preset", "ultrafast", "-bf", "0", "-crf", "18", "-pix_fmt", "yuv420p", video)
		hideCommandWindow(cmd)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, output)
		}
		frames, err := foundationProbeFrames(probe, video)
		if err != nil || len(frames) != 30 || math.Abs(frames[len(frames)-1]-29.0/60) > .002 {
			t.Fatalf("60fps animation PTS: %v %v", frames, err)
		}
		pixels, err := foundationProbePixels(ffmpeg, video, 95, 60)
		if err != nil || len(pixels) != 90 {
			t.Fatalf("decoded pixel stream: %d %v", len(pixels), err)
		}
		maxBlue := byte(0)
		for i := 2; i < 54; i += 3 {
			if pixels[i] > maxBlue {
				maxBlue = pixels[i]
			}
		}
		if maxBlue < 65 || pixels[89] > 45 {
			t.Fatal("feedback did not appear and fade in encoded video")
		}
		for index, millis := range []int{0, 50, 100, 180, 240, 300} {
			frame := clickRasterImage(p, born.Add(time.Duration(millis)*time.Millisecond))
			draw.Draw(strip, image.Rect(index*160, variant*120, (index+1)*160, (variant+1)*120), frame, image.Point{}, draw.Src)
		}
		if artifact != "" {
			data, err := os.ReadFile(video)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(artifact, fmt.Sprintf("feedback-%d.mp4", variant)), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if artifact != "" {
		file, err := os.Create(filepath.Join(artifact, "feedback-strip.png"))
		if err != nil {
			t.Fatal(err)
		}
		err = png.Encode(file, strip)
		file.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
}
