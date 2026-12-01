package main

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

func TestValidateSegments(t *testing.T) {
	good := []Segment{{0, 1.2}, {2, 5.8}}
	if err := validateSegments(good, 7); err != nil {
		t.Fatal(err)
	}
	bad := [][]Segment{{}, {{3, 2}}, {{0, 2}, {1, 3}}, {{0, 8}}}
	for _, s := range bad {
		if err := validateSegments(s, 7); err == nil {
			t.Fatalf("accepted invalid segments: %+v", s)
		}
	}
}
func TestOfflineRender(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe unavailable")
	}
	src := filepath.Join("..", "assets", "demo.mp4")
	if _, err := os.Stat(src); err != nil {
		t.Skip("demo mp4 missing")
	}
	dir := t.TempDir()
	output := filepath.Join(dir, "rendered.mp4")
	job := ExportJob{Source: src, Output: output, Segments: []Segment{{Start: 0, End: 1.5}, {Start: 3, End: 4.3}}}
	b, _ := json.Marshal(job)
	file := filepath.Join(dir, "job.json")
	if err := os.WriteFile(file, b, 0600); err != nil {
		t.Fatal(err)
	}
	if err := renderJob(file); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(output)
	if err != nil || st.Size() == 0 {
		t.Fatalf("invalid output: %v", err)
	}
	dur := mediaDuration(findProgram("ffprobe"), output)
	if dur < 2.5 || dur > 3.1 {
		t.Fatalf("duration = %v, wanted near 2.8s", dur)
	}
}

func TestRenderSpeed(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe unavailable")
	}
	src := filepath.Join("..", "assets", "demo.mp4")
	for _, tc := range []struct{ speed, want float64 }{{0.5, 4}, {2, 1}} {
		dir := t.TempDir()
		output := filepath.Join(dir, "out.mp4")
		job := ExportJob{Source: src, Output: output, Segments: []Segment{{Start: 0.5, End: 2.5}}, Speed: tc.speed}
		data, err := json.Marshal(job)
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "job.json")
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
		if err := renderJob(file); err != nil {
			t.Fatal(err)
		}
		if dur := mediaDuration(findProgram("ffprobe"), output); dur < tc.want-0.15 || dur > tc.want+0.15 {
			t.Fatalf("speed %v: duration %v, want %v", tc.speed, dur, tc.want)
		}
	}
}

func TestRenderOutputSettings(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe unavailable")
	}
	dir := t.TempDir()
	output := filepath.Join(dir, "out.mp4")
	job := ExportJob{Source: filepath.Join("..", "assets", "demo.mp4"), Output: output, Segments: []Segment{{Start: 0, End: 1}}, Height: 720, FPS: 24}
	data, err := json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "job.json")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := renderJob(file); err != nil {
		t.Fatal(err)
	}
	b, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=height,r_frame_rate", "-of", "json", output).Output()
	if err != nil {
		t.Fatal(err)
	}
	var info struct {
		Streams []struct {
			Height int    `json:"height"`
			Rate   string `json:"r_frame_rate"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(b, &info); err != nil {
		t.Fatal(err)
	}
	if len(info.Streams) != 1 || info.Streams[0].Height != 720 || info.Streams[0].Rate != "24/1" {
		t.Fatalf("unexpected output stream: %s", b)
	}
}

func TestCropExport(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe unavailable")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src.mp4")
	out := filepath.Join(dir, "out.mp4")
	cmd := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc=size=320x180:rate=25:duration=2", "-c:v", "libx264", "-pix_fmt", "yuv420p", src)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v %s", err, b)
	}
	job := ExportJob{Source: src, Output: out, Segments: []Segment{{Start: 0, End: 1.5}}, Speed: 1, Crop: &CropRect{X: 0.25, Y: 0, W: 0.3125, H: 1}}
	b, _ := json.Marshal(job)
	file := filepath.Join(dir, "job.json")
	if err := os.WriteFile(file, b, 0600); err != nil {
		t.Fatal(err)
	}
	if err := renderJob(file); err != nil {
		t.Fatal(err)
	}
	b, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=width,height", "-of", "json", out).Output()
	if err != nil {
		t.Fatal(err)
	}
	var info struct {
		Streams []struct {
			Width  int `json:"width"`
			Height int `json:"height"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(b, &info); err != nil {
		t.Fatal(err)
	}
	if len(info.Streams) != 1 || info.Streams[0].Width != 100 || info.Streams[0].Height != 180 {
		t.Fatalf("wrong crop: %s", b)
	}
	if validCrop(&CropRect{X: .9, Y: 0, W: .5, H: 1}) {
		t.Fatal("accepted out-of-bounds crop")
	}
}

func TestAudioExport(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe unavailable")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "source.mp4")
	out := filepath.Join(dir, "output.mp4")
	cmd := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc=size=160x90:rate=30:duration=4", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=4", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", src)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v %s", err, b)
	}
	job := ExportJob{Source: src, Output: out, Segments: []Segment{{Start: 0, End: 1}, {Start: 2, End: 3}}, Speed: 2}
	b, _ := json.Marshal(job)
	file := filepath.Join(dir, "job.json")
	if err := os.WriteFile(file, b, 0600); err != nil {
		t.Fatal(err)
	}
	if err := renderJob(file); err != nil {
		t.Fatal(err)
	}
	a, err := hasAudio(findProgram("ffprobe"), out)
	if err != nil || !a {
		t.Fatalf("missing audio: %v", err)
	}
	if d := mediaDuration(findProgram("ffprobe"), out); d < 0.9 || d > 1.15 {
		t.Fatalf("duration %v", d)
	}
	probe, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_type,duration", "-of", "json", out).Output()
	if err != nil {
		t.Fatal(err)
	}
	var streams struct {
		Streams []struct {
			Kind     string `json:"codec_type"`
			Duration string `json:"duration"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(probe, &streams); err != nil {
		t.Fatal(err)
	}
	for _, s := range streams.Streams {
		if s.Kind == "video" || s.Kind == "audio" {
			d, err := strconv.ParseFloat(s.Duration, 64)
			if err != nil || d < 0.85 || d > 1.15 {
				t.Fatalf("%s duration %s", s.Kind, s.Duration)
			}
		}
	}
	wave := filepath.Join(dir, "wave.json")
	waveFile := filepath.Join(dir, "wave-job.json")
	data, _ := json.Marshal(WaveJob{Source: src, Output: wave})
	if err := os.WriteFile(waveFile, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := waveJob(waveFile); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(wave)
	if err != nil {
		t.Fatal(err)
	}
	var peaks []float64
	if err := json.Unmarshal(data, &peaks); err != nil {
		t.Fatal(err)
	}
	if len(peaks) < 100 || len(peaks) > 1000 {
		t.Fatalf("waveform bins: %d", len(peaks))
	}
	for _, v := range peaks[len(peaks)/10 : len(peaks)*9/10] {
		if v < 0.005 {
			t.Fatal("unexpected gap in continuous waveform")
		}
	}
	max := 0.0
	for _, v := range peaks {
		if v > max {
			max = v
		}
	}
	if max < 0.01 {
		t.Fatalf("waveform lacks signal: %v", max)
	}
}

func TestDelayedAudioKeepsOffset(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe unavailable")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "delayed.mp4")
	out := filepath.Join(dir, "out.mp4")
	cmd := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc=size=160x90:rate=30:duration=4", "-itsoffset", "1", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=3", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", src)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v %s", err, b)
	}
	job := ExportJob{Source: src, Output: out, Segments: []Segment{{Start: 0, End: 3}}, Speed: 1}
	b, _ := json.Marshal(job)
	path := filepath.Join(dir, "job.json")
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	if err := renderJob(path); err != nil {
		t.Fatal(err)
	}
	peak := func(at string) int {
		t.Helper()
		b, err := exec.Command("ffmpeg", "-v", "error", "-ss", at, "-i", out, "-t", "0.2", "-map", "0:a:0", "-ac", "1", "-ar", "8000", "-f", "s16le", "-").Output()
		if err != nil {
			t.Fatal(err)
		}
		max := 0
		for i := 0; i+1 < len(b); i += 2 {
			v := int(int16(binary.LittleEndian.Uint16(b[i:])))
			if v < 0 {
				v = -v
			}
			if v > max {
				max = v
			}
		}
		return max
	}
	if p := peak("0.25"); p > 200 {
		t.Fatalf("expected initial silence, peak %d", p)
	}
	if p := peak("1.4"); p < 500 {
		t.Fatalf("expected delayed tone, peak %d", p)
	}
	wave := filepath.Join(dir, "wave.json")
	wp := filepath.Join(dir, "wave-job.json")
	data, _ := json.Marshal(WaveJob{Source: src, Output: wave})
	if err := os.WriteFile(wp, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := waveJob(wp); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(wave)
	if err != nil {
		t.Fatal(err)
	}
	var peaks []float64
	if err := json.Unmarshal(data, &peaks); err != nil {
		t.Fatal(err)
	}
	if len(peaks) < 100 || peaks[len(peaks)*8/100] > 0.005 || peaks[len(peaks)*35/100] < 0.01 {
		t.Fatalf("wave offset wrong: length=%d", len(peaks))
	}
}
