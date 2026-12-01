package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestEditorMuteExport(t *testing.T) {
	ff := findProgram("ffmpeg")
	probe := findProgram("ffprobe")
	if ff == "" || probe == "" {
		t.Fatal("offline FFmpeg and ffprobe are required")
	}
	dir := t.TempDir()
	withAudio := filepath.Join(dir, "source-audio.mp4")
	withoutAudio := filepath.Join(dir, "source-silent.mp4")
	for _, tc := range []struct {
		path  string
		audio bool
	}{{withAudio, true}, {withoutAudio, false}} {
		args := []string{"-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=30:duration=1.6"}
		if tc.audio {
			args = append(args, "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=1.6", "-c:a", "aac")
		}
		args = append(args, "-c:v", "libx264", "-pix_fmt", "yuv420p", tc.path)
		cmd := exec.Command(ff, args...)
		hideCommandWindow(cmd)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("fixture: %v %s", err, out)
		}
	}
	for _, tc := range []struct {
		name string
		src  string
		mute any
		want bool
	}{
		{"legacy-missing", withAudio, nil, true},
		{"unmuted", withAudio, false, true},
		{"muted", withAudio, true, false},
		{"silent-unmuted", withoutAudio, false, false},
		{"silent-muted", withoutAudio, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			output := filepath.Join(dir, tc.name+".mp4")
			job := map[string]any{"source": tc.src, "output": output, "segments": []Segment{{0, 0.4}, {0.8, 1.4}}, "height": 720, "fps": 24}
			if tc.mute != nil {
				job["mute"] = tc.mute
			}
			data, _ := json.Marshal(job)
			path := filepath.Join(dir, tc.name+".json")
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			if err := renderJob(path); err != nil {
				t.Fatal(err)
			}
			audio, err := hasAudio(probe, output)
			if err != nil || audio != tc.want {
				t.Fatalf("audio=%v want=%v error=%v", audio, tc.want, err)
			}
			cmd := exec.Command(probe, "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=height,r_frame_rate", "-of", "json", output)
			hideCommandWindow(cmd)
			b, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			var info struct {
				Streams []struct {
					Height int
					Rate   string `json:"r_frame_rate"`
				}
			}
			if err := json.Unmarshal(b, &info); err != nil || len(info.Streams) != 1 || info.Streams[0].Height != 720 || info.Streams[0].Rate != "24/1" {
				t.Fatalf("video properties: %s error=%v", b, err)
			}
			if duration := mediaDuration(probe, output); duration < 0.9 || duration > 1.15 {
				t.Fatalf("edited duration=%v", duration)
			}
		})
	}
}
