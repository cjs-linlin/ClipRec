//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func recordingJoinMediaCommand(t *testing.T, executable string, args ...string) []byte {
	t.Helper()
	cmd := exec.Command(executable, args...)
	hideCommandWindow(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		t.Fatalf("offline join media command: %v\n%s", err, stderr.String())
	}
	return data
}

func recordingJoinMediaFixture(t *testing.T, ff, probe, dir string, index, frames int, audio bool) recordingJoinPart {
	t.Helper()
	video := filepath.Join(dir, fmt.Sprintf(".part-%d.mp4", index))
	duration := float64(frames) * 1001 / 30000
	colors := []string{"red", "lime", "blue"}
	pattern := fmt.Sprintf("color=c=%s:s=180x120:r=30000/1001:d=3,drawbox=x=0:y=0:w=24:h=120:color=white:t=fill,drawbox=x=156:y=0:w=24:h=120:color=black:t=fill", colors[index%3])
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y", "-f", "lavfi", "-i", pattern}
	if audio {
		// An actual delayed pulse with a longer silent tail exercises both
		// audio-origin preservation and video-authoritative segment length.
		delay := max(7, 47-index*13)
		tone := fmt.Sprintf("sine=frequency=%d:sample_rate=48000:duration=0.075,adelay=%d,apad=whole_dur=%s", 440*(index+1), delay, zoomExportNumber(duration+.2))
		args = append(args, "-f", "lavfi", "-i", tone)
	}
	args = append(args, "-map", "0:v:0", "-vf", fmt.Sprintf("trim=end_frame=%d,setpts=PTS-STARTPTS", frames))
	if audio {
		args = append(args, "-map", "1:a:0", "-c:a", "aac", "-b:a", "192k")
	} else {
		args = append(args, "-an")
	}
	args = append(args, "-c:v", "libx264", "-preset", "ultrafast", "-crf", "18", "-bf", "0", "-pix_fmt", "yuv420p", video)
	recordingJoinMediaCommand(t, ff, args...)
	p, err := probeRecordingJoinPart(context.Background(), probe, video)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(p.duration-duration) > .000001 {
		t.Fatalf("fixture video duration=%g wanted=%g", p.duration, duration)
	}
	doc := ZoomSidecar{Version: ZoomSidecarVersion, Spec: DefaultZoomSpec(), Source: p.source, State: "complete", ClockTrusted: true, Events: []ZoomEvent{{Kind: "down", Time: .01, X: .5, Y: .5}, {Kind: "up", Time: math.Min(.16, duration-.001)}}}
	if err = WriteZoomSidecar(video, doc); err != nil {
		t.Fatal(err)
	}
	return p
}

func recordingJoinMediaFrames(t *testing.T, ff, probe, video string) ([]float64, []byte) {
	t.Helper()
	data := recordingJoinMediaCommand(t, probe, "-v", "error", "-select_streams", "v:0", "-show_frames", "-show_entries", "frame=best_effort_timestamp_time", "-of", "json", video)
	var result struct {
		Frames []struct {
			Time string `json:"best_effort_timestamp_time"`
		} `json:"frames"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	times := make([]float64, len(result.Frames))
	for i, frame := range result.Frames {
		var err error
		if times[i], err = strconv.ParseFloat(frame.Time, 64); err != nil {
			t.Fatal(err)
		}
	}
	pixels := recordingJoinMediaCommand(t, ff, "-v", "error", "-nostdin", "-i", video, "-map", "0:v:0", "-fps_mode", "passthrough", "-pix_fmt", "rgb24", "-f", "rawvideo", "-")
	if len(pixels) != len(times)*180*120*3 {
		t.Fatalf("decoded frame count differs from probe: %d / %d", len(pixels), len(times))
	}
	return times, pixels
}

func recordingJoinMediaPCM(t *testing.T, ff, video string) []float64 {
	t.Helper()
	data := recordingJoinMediaCommand(t, ff, "-v", "error", "-nostdin", "-i", video, "-map", "0:a:0", "-ac", "1", "-ar", "48000", "-c:a", "pcm_f32le", "-f", "f32le", "-")
	pcm := make([]float64, len(data)/4)
	for i := range pcm {
		pcm[i] = float64(math.Float32frombits(binary.LittleEndian.Uint32(data[i*4:])))
	}
	return pcm
}

func recordingJoinMediaOnset(pcm []float64, start, end float64) float64 {
	lo, hi := int(start*48000), min(len(pcm)-96, int(end*48000))
	for i := max(lo, 0); i < hi; i++ {
		square := 0.0
		for j := i; j < i+96; j++ {
			square += pcm[j] * pcm[j]
		}
		if math.Sqrt(square/96) > .025 {
			return float64(i) / 48000
		}
	}
	return -1
}

func TestRecordingJoinOfflineMediaMatrix(t *testing.T) {
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	if ff == "" || probe == "" {
		t.Fatal("local FFmpeg and ffprobe required")
	}
	for _, sample := range []struct {
		name   string
		frames []int
		audio  []bool
	}{
		{"two-video-only", []int{11, 7}, []bool{false, false}},
		{"three-video-only", []int{11, 7, 13}, []bool{false, false, false}},
		{"two-audio", []int{11, 7}, []bool{true, true}},
		{"three-audio", []int{11, 7, 13}, []bool{true, true, true}},
		{"mixed-audio", []int{11, 7, 13}, []bool{true, false, true}},
		{"single-frame-parts", []int{1, 1, 1}, []bool{false, false, false}},
	} {
		t.Run(sample.name, func(t *testing.T) {
			dir := recordingJoinTestDir(t)
			var paths []string
			var parts []recordingJoinPart
			for i, n := range sample.frames {
				p := recordingJoinMediaFixture(t, ff, probe, dir, i, n, sample.audio[i])
				paths, parts = append(paths, p.video), append(parts, p)
			}
			output := filepath.Join(dir, "final.mp4")
			var joinErr error
			if sample.name == "three-audio" {
				for _, path := range []string{output, ZoomSidecarPath(output)} {
					if err := os.WriteFile(path, nil, 0600); err != nil {
						t.Fatal(err)
					}
				}
				joinErr = joinReservedRecordingPartsContext(context.Background(), ff, probe, paths, output)
			} else {
				joinErr = joinRecordingParts(ff, probe, paths, output)
			}
			if joinErr != nil {
				t.Fatal(joinErr)
			}
			times, pixels := recordingJoinMediaFrames(t, ff, probe, output)
			offset, frameIndex, maxError := 0.0, 0, 0.0
			for i, p := range parts {
				for frame := 0; frame < sample.frames[i]; frame++ {
					if frameIndex >= len(times) {
						t.Fatal("join lost source frames")
					}
					expected := offset + float64(frame)*1001/30000
					delta := math.Abs(times[frameIndex] - expected)
					maxError = math.Max(maxError, delta)
					if delta > .000025 {
						t.Fatalf("part %d frame %d timeline delta=%g actual=%g expected=%g", i, frame, delta, times[frameIndex], expected)
					}
					base := frameIndex * 180 * 120 * 3
					left := pixels[base+(60*180+5)*3:][:3]
					right := pixels[base+(60*180+170)*3:][:3]
					center := pixels[base+(60*180+90)*3:][:3]
					if left[0] < 220 || left[1] < 220 || left[2] < 220 || right[0] > 30 || right[1] > 30 || right[2] > 30 || center[i%3] < 200 {
						t.Fatalf("part %d source was cropped/scaled or colors reordered: left=%v right=%v center=%v", i, left, right, center)
					}
					frameIndex++
				}
				offset += p.duration
			}
			if frameIndex != len(times) {
				t.Fatalf("unexpected duplicated frames: %d vs %d", len(times), frameIndex)
			}
			var doc ZoomSidecar
			data, err := os.ReadFile(ZoomSidecarPath(output))
			if err != nil || json.Unmarshal(data, &doc) != nil || !doc.ClockTrusted || len(doc.Events) != 2*len(parts) {
				t.Fatalf("final events: %v %s", err, data)
			}
			final, err := probeZoomSource(probe, output)
			if err != nil || !sameZoomSource(doc.Source, final) || math.Abs(final.Duration-offset) > .002 {
				t.Fatalf("final source rebinding: %+v total=%g err=%v", doc.Source, offset, err)
			}
			offset = 0
			for i, p := range parts {
				if math.Abs(doc.Events[2*i].Time-(offset+.01)) > 1e-9 {
					t.Fatalf("event offset part %d: %+v", i, doc.Events)
				}
				if _, err = os.Stat(p.video); err != nil {
					t.Fatal("join removed an input", err)
				}
				offset += p.duration
			}
			withAudio := false
			for _, has := range sample.audio {
				withAudio = withAudio || has
			}
			if found, err := hasAudio(probe, output); err != nil || found != withAudio {
				t.Fatalf("audio presence: %t %v", found, err)
			}
			if withAudio {
				pcm := recordingJoinMediaPCM(t, ff, output)
				offset = 0
				for i, p := range parts {
					if sample.audio[i] {
						sourcePCM := recordingJoinMediaPCM(t, ff, p.video)
						// Decoding to raw PCM discards its stream start PTS;
						// our fixture's adelay is encoded as actual silence.
						sourceOnset := recordingJoinMediaOnset(sourcePCM, 0, .15)
						joinedOnset := recordingJoinMediaOnset(pcm, offset, offset+.15)
						if sourceOnset < 0 || joinedOnset < 0 || math.Abs(joinedOnset-offset-sourceOnset) > .003 {
							t.Fatalf("part %d audio delay drift: source=%g joined=%g offset=%g", i, sourceOnset, joinedOnset, offset)
						}
					}
					offset += p.duration
				}
			}
			t.Logf("parts=%d total=%.9f maximum frame timestamp error=%.9f", len(parts), offset, maxError)
		})
	}
}

func TestRecordingJoinSinglePartCopiesAndRebinds(t *testing.T) {
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	if ff == "" || probe == "" {
		t.Fatal("local FFmpeg and ffprobe required")
	}
	dir := recordingJoinTestDir(t)
	p := recordingJoinMediaFixture(t, ff, probe, dir, 0, 11, true)
	output := filepath.Join(dir, "single.mp4")
	before, _ := os.ReadFile(p.video)
	if err := joinRecordingParts(ff, probe, []string{p.video}, output); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(output)
	if !bytes.Equal(before, after) {
		t.Fatal("single-part recording was reencoded")
	}
	reserved := filepath.Join(dir, "reserved.mp4")
	for _, path := range []string{reserved, ZoomSidecarPath(reserved)} {
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if err = file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := joinReservedRecordingPartsContext(context.Background(), ff, probe, []string{p.video}, reserved); err != nil {
		t.Fatal(err)
	}
	reservedBytes, _ := os.ReadFile(reserved)
	if !bytes.Equal(before, reservedBytes) {
		t.Fatal("reserved single-part video changed bytes")
	}
	if _, warning := loadVideoZoom(reserved, probe); warning != "" {
		t.Fatalf("reserved output sidecar did not rebind: %s", warning)
	}
	program, warning := loadVideoZoom(output, probe)
	if warning != "" || EvaluateZoom(program, .1).S <= 1 {
		t.Fatalf("rebound sidecar unavailable: %s", warning)
	}
	if err := joinRecordingParts(ff, probe, []string{p.video}, output); err == nil {
		t.Fatal("join overwrote an existing recording")
	}
	retained, _ := os.ReadFile(output)
	if !bytes.Equal(after, retained) {
		t.Fatal("existing recording changed on duplicate destination")
	}
	if err := os.Remove(ZoomSidecarPath(p.video)); err != nil {
		t.Fatal(err)
	}
	disabled := filepath.Join(dir, "disabled.mp4")
	if err := joinRecordingParts(ff, probe, []string{p.video}, disabled); err != nil {
		t.Fatal(err)
	}
	if _, warning = loadVideoZoom(disabled, probe); !strings.Contains(warning, "停用") {
		t.Fatalf("missing segment sidecar did not report fallback: %s", warning)
	}
}

func TestRecordingJoinAudioTimestampDelay(t *testing.T) {
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	if ff == "" || probe == "" {
		t.Fatal("local FFmpeg and ffprobe required")
	}
	dir := recordingJoinTestDir(t)
	first := recordingJoinMediaFixture(t, ff, probe, dir, 0, 11, true)
	second := recordingJoinMediaFixture(t, ff, probe, dir, 1, 7, true)
	shifted := filepath.Join(dir, ".delayed.mp4")
	recordingJoinMediaCommand(t, ff, "-v", "error", "-nostdin", "-y", "-copyts", "-i", first.video, "-map", "0:v:0", "-map", "0:a:0", "-c:v", "copy", "-af", "asetpts=PTS+0.061/TB", "-c:a", "aac", "-b:a", "192k", "-avoid_negative_ts", "disabled", shifted)
	p, err := probeRecordingJoinPart(context.Background(), probe, shifted)
	if err != nil {
		t.Fatal(err)
	}
	doc := ZoomSidecar{Version: ZoomSidecarVersion, Spec: DefaultZoomSpec(), Source: p.source, State: "complete", ClockTrusted: true, Events: []ZoomEvent{}}
	if err = WriteZoomSidecar(shifted, doc); err != nil {
		t.Fatal(err)
	}
	data := recordingJoinMediaCommand(t, probe, "-v", "error", "-select_streams", "a:0", "-show_frames", "-show_entries", "frame=best_effort_timestamp_time", "-of", "csv=p=0", shifted)
	line := strings.Split(strings.TrimSpace(string(data)), "\n")[0]
	audioFirst, err := strconv.ParseFloat(strings.TrimSpace(strings.Split(line, ",")[0]), 64)
	if err != nil || audioFirst < .02 {
		t.Fatalf("fixture has no real audio PTS delay: %q %v", line, err)
	}
	output := filepath.Join(dir, "delayed-final.mp4")
	if err = joinRecordingParts(ff, probe, []string{shifted, second.video}, output); err != nil {
		t.Fatal(err)
	}
	sourceOnset := recordingJoinMediaOnset(recordingJoinMediaPCM(t, ff, shifted), 0, .2)
	joinedOnset := recordingJoinMediaOnset(recordingJoinMediaPCM(t, ff, output), 0, .2)
	if sourceOnset < 0 || joinedOnset < 0 || math.Abs(joinedOnset-sourceOnset-audioFirst) > .003 {
		t.Fatalf("audio source delay was reset: source=%g firstPTS=%g joined=%g", sourceOnset, audioFirst, joinedOnset)
	}
	t.Logf("source first audio PTS=%.6f pulse offset=%.6f joined=%.6f", audioFirst, sourceOnset, joinedOnset)
}

func TestRecordingJoinOfflineForcedBatches(t *testing.T) {
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	if ff == "" || probe == "" {
		t.Fatal("local FFmpeg and ffprobe required")
	}
	dir := recordingJoinTestDir(t)
	frameCounts := []int{11, 7, 13, 5, 9}
	var parts []recordingJoinPart
	var paths []string
	for i, count := range frameCounts {
		p := recordingJoinMediaFixture(t, ff, probe, dir, i, count, true)
		parts, paths = append(parts, p), append(paths, p.video)
	}
	output := filepath.Join(dir, "batched-final.mp4")
	if err := joinRecordingPartsOwnedBatch(context.Background(), ff, probe, paths, output, false, 2); err != nil {
		t.Fatal(err)
	}
	times, _ := recordingJoinMediaFrames(t, ff, probe, output)
	pcm := recordingJoinMediaPCM(t, ff, output)
	var doc ZoomSidecar
	data, err := os.ReadFile(ZoomSidecarPath(output))
	if err != nil || json.Unmarshal(data, &doc) != nil || !doc.ClockTrusted || len(doc.Events) != 2*len(parts) {
		t.Fatalf("batched events: %v %s", err, data)
	}
	offset, frameIndex, maxError := 0.0, 0, 0.0
	for i, p := range parts {
		for frame := 0; frame < frameCounts[i]; frame++ {
			if frameIndex >= len(times) {
				t.Fatal("batched join lost source frames")
			}
			delta := math.Abs(times[frameIndex] - offset - float64(frame)*1001/30000)
			maxError = math.Max(maxError, delta)
			if delta > .000025 {
				t.Fatalf("batched video drift at part %d: %g", i, delta)
			}
			frameIndex++
		}
		if math.Abs(doc.Events[2*i].Time-offset-.01) > 1e-9 {
			t.Fatalf("batched event offset drift at part %d: %+v", i, doc.Events)
		}
		sourceOnset := recordingJoinMediaOnset(recordingJoinMediaPCM(t, ff, p.video), 0, .15)
		joinedOnset := recordingJoinMediaOnset(pcm, offset, offset+.15)
		if sourceOnset < 0 || joinedOnset < 0 || math.Abs(joinedOnset-offset-sourceOnset) > .003 {
			t.Fatalf("batched audio delay drift part %d: source=%g joined=%g offset=%g", i, sourceOnset, joinedOnset, offset)
		}
		if _, err = os.Stat(p.video); err != nil {
			t.Fatal("batch cleanup removed an original source", err)
		}
		offset += p.duration
	}
	if frameIndex != len(times) {
		t.Fatal("batched join duplicated source frames")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	_, cleanup, cancelErr := prepareRecordingJoinBatches(ctx, ff, probe, parts, dir, 2)
	cleanup()
	cancel()
	if !errors.Is(cancelErr, context.DeadlineExceeded) {
		t.Fatalf("in-flight batch cancellation: %v", cancelErr)
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasPrefix(file.Name(), ".cliprec-batch-") || strings.HasPrefix(file.Name(), ".cliprec-join-") || strings.HasPrefix(file.Name(), ".cliprec-filter-") {
			t.Fatal("join left an intermediate artifact:", file.Name())
		}
	}
	t.Logf("forced batch=2 five parts total=%.9f max video error=%.9f, no intermediate artifacts", offset, maxError)
}

func TestRecordingJoinFFmpegContextCancellation(t *testing.T) {
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	if ff == "" || probe == "" {
		t.Fatal("local FFmpeg and ffprobe required")
	}
	dir := recordingJoinTestDir(t)
	p := recordingJoinMediaFixture(t, ff, probe, dir, 0, 11, true)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	// Exercise the real FFmpeg CommandContext path with deterministic files;
	// the deadline kills and joins it without capture devices or windows.
	start := time.Now()
	err := encodeRecordingJoin(ctx, ff, []recordingJoinPart{p, p}, filepath.Join(dir, "cancelled.mp4"))
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > time.Second {
		t.Fatalf("cancelled FFmpeg did not return promptly: %v", err)
	}
	if _, err = os.Stat(p.video); err != nil {
		t.Fatal("cancellation removed the input", err)
	}
}

func TestRecordingJoinStreamCopyPreservesPixelsWithQuotedPaths(t *testing.T) {
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	if ff == "" || probe == "" {
		t.Fatal("local FFmpeg and ffprobe required")
	}
	dir := filepath.Join(recordingJoinTestDir(t), "copy path's 录制")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	first := recordingJoinMediaFixture(t, ff, probe, dir, 0, 11, true)
	second := recordingJoinMediaFixture(t, ff, probe, dir, 1, 7, true)
	parts := []recordingJoinPart{first, second}
	if !recordingJoinCanCopyVideo(parts) {
		t.Fatal("same-session baseline H264 did not qualify for stream copy")
	}
	output := filepath.Join(dir, "final.mp4")
	if err := copyRecordingJoinVideo(context.Background(), ff, parts, output); err != nil {
		t.Fatal(err)
	}
	var expected []byte
	for _, p := range parts {
		_, pixels := recordingJoinMediaFrames(t, ff, probe, p.video)
		expected = append(expected, pixels...)
	}
	_, actual := recordingJoinMediaFrames(t, ff, probe, output)
	if !bytes.Equal(expected, actual) {
		t.Fatal("video-copy join changed decoded source pixels")
	}
	parts[1].copySignature = ""
	if recordingJoinCanCopyVideo(parts) {
		t.Fatal("unknown/incompatible stream entered the copy path")
	}
	if err := os.WriteFile(output, []byte("personal"), 0600); err != nil {
		t.Fatal(err)
	}
	parts[1].copySignature = parts[0].copySignature
	if err := encodeRecordingJoin(context.Background(), ff, parts, output); err == nil {
		t.Fatal("copy join accepted an existing output")
	}
	data, err := os.ReadFile(output)
	if err != nil || string(data) != "personal" {
		t.Fatal("copy fallback removed an existing recording")
	}
}

func TestRecordingJoinCopyRequiresCompatibleH264Profile(t *testing.T) {
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	if ff == "" || probe == "" {
		t.Fatal("local FFmpeg and ffprobe required")
	}
	for _, sample := range []struct {
		name, expected string
		options        []string
		compatible     bool
	}{
		{"main", "Main", []string{"-profile:v", "main"}, true},
		{"high", "High", []string{"-profile:v", "high"}, false},
		{"lossless-420", "High 4:4:4 Predictive", []string{"-qp", "0"}, false},
	} {
		t.Run(sample.name, func(t *testing.T) {
			video := filepath.Join(recordingJoinTestDir(t), "profile.mp4")
			args := []string{"-v", "error", "-nostdin", "-y", "-f", "lavfi", "-i", "testsrc2=size=180x120:rate=30:duration=0.2", "-an", "-c:v", "libx264", "-preset", "veryfast", "-bf", "0", "-pix_fmt", "yuv420p"}
			args = append(append(args, sample.options...), video)
			recordingJoinMediaCommand(t, ff, args...)
			profile := strings.TrimSpace(string(recordingJoinMediaCommand(t, probe, "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=profile", "-of", "default=nw=1:nk=1", video)))
			if profile != sample.expected {
				t.Fatalf("fixture profile=%q expected=%q", profile, sample.expected)
			}
			part, err := probeRecordingJoinPart(context.Background(), probe, video)
			if err != nil {
				t.Fatal(err)
			}
			if got := recordingJoinCanCopyVideo([]recordingJoinPart{part, part}); got != sample.compatible {
				t.Fatalf("profile %s copy=%t expected=%t", profile, got, sample.compatible)
			}
		})
	}
}
