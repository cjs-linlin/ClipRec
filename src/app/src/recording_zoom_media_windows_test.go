//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Replace only capture devices with deterministic lavfi sources. Production
// encoder, fps defaults, audio codec/amix and timestamp normalization stay the
// same: no copyts, bf override, passthrough or audio timestamp filter.
func TestRecordingZoomProductionPTSWithAudioOffline(t *testing.T) {
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	if ff == "" || probe == "" {
		t.Fatal("offline FFmpeg and ffprobe required")
	}
	dir := os.Getenv("CLIPREC_ZOOM_EVIDENCE_DIR")
	if dir == "" {
		dir = t.TempDir()
	} else if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, sample := range []struct {
		rate       string
		audioCount int
	}{
		{"30", 0}, {"30", 1}, {"30", 2},
		{"30000/1001", 0}, {"30000/1001", 1}, {"30000/1001", 2},
		{"60000/1001", 0}, {"60000/1001", 1}, {"60000/1001", 2},
		{"24000/1001", 0}, {"24000/1001", 1}, {"24000/1001", 2},
	} {
		audioCount := sample.audioCount
		name := fmt.Sprintf("fps%s-audio%d", strings.ReplaceAll(sample.rate, "/", "-"), audioCount)
		t.Run(name, func(t *testing.T) {
			video := filepath.Join(dir, name+".mp4")
			base := time.Unix(1700000000, 0)
			z := newRecordingZoomCapture(video, PointRect{W: 180, H: 120}, base)
			zoomTestSend(&z.collector, zoomTestEvent(&z.collector, "f2-down", .1, 90, 60))
			zoomTestSend(&z.collector, zoomTestEvent(&z.collector, "f2-up", .3, 90, 60))
			input := fmt.Sprintf("color=c=red:s=180x120:r=%s:d=0.3[a];color=c=blue:s=180x120:r=%s:d=0.3[b];[a][b]concat=n=2:v=1:a=0,settb=AVTB,setpts=PTS+1700000000/TB", sample.rate, sample.rate)
			args := []string{"-hide_banner", "-loglevel", "info", "-debug_ts", "-nostdin", "-y", "-f", "lavfi", "-i", input}
			for i := 0; i < audioCount; i++ {
				args = append(args, "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=0.6")
			}
			args = append(args, "-map", "0:v:0")
			if audioCount == 1 {
				args = append(args, "-map", "1:a:0", "-c:a", "aac", "-b:a", "192k")
			} else if audioCount == 2 {
				args = append(args, "-filter_complex", "[1:a:0][2:a:0]amix=inputs=2:duration=longest:normalize=0[a]", "-map", "[a]", "-c:a", "aac", "-b:a", "192k")
			} else {
				args = append(args, "-an")
			}
			args = append(args, "-c:v", "libx264", "-preset", "ultrafast", "-crf", "23", "-pix_fmt", "yuv420p", video)
			cmd := exec.Command(ff, args...)
			hideCommandWindow(cmd)
			cmd.Stderr = &z.stderr
			if err := cmd.Run(); err != nil {
				_ = z.finalize(probe, base.Add(600*time.Millisecond), true, false)
				t.Fatalf("production-equivalent fixture: %v\n%s", err, z.stderr.bytes())
			}
			z.collector.stop(base.Add(600*time.Millisecond), "")
			if err := z.finalize(probe, base.Add(600*time.Millisecond), false, true); err != nil {
				t.Fatal(err)
			}
			var doc ZoomSidecar
			data, err := os.ReadFile(ZoomSidecarPath(video))
			if err != nil {
				t.Fatal(err)
			}
			if err = json.Unmarshal(data, &doc); err != nil {
				t.Fatal(err)
			}
			if !doc.ClockTrusted || doc.State != "complete" || doc.Source.FirstPTS != 0 || len(doc.Events) != 2 || math.Abs(doc.Events[0].Time-.1) > 1e-8 {
				t.Fatalf("production first-input/encoder/output association: %+v", doc)
			}
			clock := z.stderr.clock(base, doc.Source.FirstPTS)
			if clock.firstInput.UnixNano() != base.UnixNano() || z.stderr.encoder.Ticks != 0 {
				t.Fatal("integer first frame was not preserved")
			}
			expectedTimeBase := "1/30"
			if sample.rate != "30" {
				expectedTimeBase = "1001/" + strings.Split(sample.rate, "/")[0]
			}
			if actual := fmt.Sprintf("%d/%d", z.stderr.encoder.Num, z.stderr.encoder.Den); actual != expectedTimeBase {
				t.Fatalf("fixture did not exercise the requested rational time base: got %s, want %s", actual, expectedTimeBase)
			}
			program, warning := loadVideoZoom(video, probe)
			if warning != "" || EvaluateZoom(program, .2).S <= 1 {
				t.Fatalf("finalized rational-clock sidecar did not enable preview/export model: %s", warning)
			}
			cmd = exec.Command(probe, "-v", "error", "-show_entries", "stream=codec_type,has_b_frames,start_time,duration:format=duration", "-of", "json", video)
			hideCommandWindow(cmd)
			metadata, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			var streams struct {
				Streams []struct {
					Type     string `json:"codec_type"`
					BFrames  int    `json:"has_b_frames"`
					Start    string `json:"start_time"`
					Duration string `json:"duration"`
				} `json:"streams"`
			}
			if err = json.Unmarshal(metadata, &streams); err != nil {
				t.Fatal(err)
			}
			if len(streams.Streams) != 1+min(audioCount, 1) || streams.Streams[0].BFrames != 0 || streams.Streams[0].Start != "0.000000" {
				t.Fatalf("production encoder defaults/audio changed: %s", metadata)
			}
			if audioCount > 0 && streams.Streams[1].Start != "0.000000" {
				t.Fatalf("audio start shifted: %s", metadata)
			}
			// The only production argument change is diagnostic verbosity. Verify
			// decoded video/audio bytes and their frame timestamps match the old
			// error-only invocation, rather than merely comparing stream counts.
			baseline := filepath.Join(dir, name+"-baseline.mp4")
			baselineArgs := make([]string, 0, len(args))
			for i, arg := range args {
				if arg == "-debug_ts" {
					continue
				}
				if i > 0 && args[i-1] == "-loglevel" {
					arg = "error"
				}
				if i == len(args)-1 {
					arg = baseline
				}
				baselineArgs = append(baselineArgs, arg)
			}
			cmd = exec.Command(ff, baselineArgs...)
			hideCommandWindow(cmd)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("baseline fixture: %v %s", err, output)
			}
			frameHashes := func(path string) []byte {
				cmd := exec.Command(ff, "-v", "error", "-i", path, "-map", "0", "-f", "framemd5", "-")
				hideCommandWindow(cmd)
				output, err := cmd.Output()
				if err != nil {
					t.Fatal(err)
				}
				return output
			}
			currentFrames, baselineFrames := frameHashes(video), frameHashes(baseline)
			if !bytes.Equal(currentFrames, baselineFrames) {
				t.Fatal("diagnostic capture changed decoded audio/video or timestamps")
			}
			_ = os.WriteFile(video+".framemd5", currentFrames, 0600)
			_ = os.WriteFile(video+".probe.json", metadata, 0600)
			_ = os.WriteFile(video+".retained.log", z.stderr.bytes(), 0600)
			t.Logf("audio=%d firstRaw=%d/%d firstEncoderPTS=%d time_base=%d/%d firstOutput=%.6f streams=%s", audioCount, z.stderr.input.Ticks, z.stderr.input.Den, z.stderr.encoder.Ticks, z.stderr.encoder.Num, z.stderr.encoder.Den, doc.Source.FirstPTS, metadata)
		})
	}
}

// Fake native backend only: no hook installation, HWND, desktop capture or
// operating-system input. This executes the real stage-3 dispatch/owner loop.
func TestRecordingZoomSessionF2PreservesDoubleClick(t *testing.T) {
	api, _, _ := fakeRecordingInputAPI()
	s := newRecordingClickSession(987, clickTestPolicy())
	s.zoom = &recordingZoomCapture{collector: recordingZoomCollector{base: time.Now().Add(-time.Second), region: clickTestPolicy().Region}}
	n := &nativeRecordingInput{api: api, mouseOnly: false, gate: &s.gate}
	b := newFakeClickBackend()
	go s.run(b, n)
	awaitClick(t, func() bool { return n.enabled.Load() })
	for _, e := range []struct {
		kind string
		tick uint32
	}{
		{"left-down", 100}, {"left-up", 120}, {"f2-down", 130}, {"f2-up", 140}, {"left-down", 150},
	} {
		n.bus.publish(clickTestEvent(e.kind, e.tick, 0, 0, time.Now()))
	}
	awaitClick(t, func() bool { return b.paints.Load() >= 3 })
	s.requestStop()
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
		t.Fatal("fake feedback owner did not exit")
	}
	if s.result.Metrics.Singles != 1 || s.result.Metrics.Doubles != 1 || len(s.zoom.collector.raw) != 2 || s.zoom.collector.held {
		t.Fatalf("F2 changed mouse pairing or remained held: %+v %+v", s.result, s.zoom.collector.raw)
	}
}

func TestRecordingZoomCaptureWaitsForFinalOwnerAndRejectsLateBind(t *testing.T) {
	for _, failClose := range []bool{false, true} {
		t.Run(fmt.Sprintf("lateOwnerError=%v", failClose), func(t *testing.T) {
			api, wake, _ := fakeRecordingInputAPI()
			release := make(chan struct{})
			api.next = func() (bool, error) { <-release; <-wake; return false, nil }
			if failClose {
				api.unhook = func(uintptr) error { return errors.New("late fake unhook failure") }
			}
			base := time.Now().Add(-time.Second)
			z := &recordingZoomCapture{video: "test.mp4", collector: recordingZoomCollector{base: base, region: clickTestPolicy().Region}}
			_, _ = z.stderr.Write([]byte(fmt.Sprintf("[vist#0:0/bmp @ a] demuxer -> ist_index:0:0 type:video pkt_pts:%d\n[vost#0:0/libx264 @ a] encoder <- type:video frame_pts:0 time_base:1/30\n", base.UnixMicro())))
			s := newRecordingClickSession(988, clickTestPolicy())
			s.zoom = z
			if !z.bindSession(s) {
				t.Fatal("initial binding rejected")
			}
			n := &nativeRecordingInput{api: api, mouseOnly: false, gate: &s.gate}
			b := newFakeClickBackend()
			go s.run(b, n)
			awaitClick(t, func() bool { return n.enabled.Load() })
			finished := make(chan struct{})
			go func() { z.finishInput(time.Now()); close(finished) }()
			select {
			case <-b.closed:
			case <-time.After(time.Second):
				t.Fatal("visuals did not close before joining input")
			}
			select {
			case <-finished:
				t.Fatal("capture finalized before input owner completed")
			default:
			}
			close(release)
			select {
			case <-finished:
			case <-time.After(2 * time.Second):
				t.Fatal("capture barrier did not finish")
			}
			if z.bindSession(newRecordingClickSession(989, clickTestPolicy())) {
				t.Fatal("late capture-start notification rebound hooks")
			}
			doc := z.finalizedDocument(ZoomSource{Name: "test.mp4", Bytes: 99, ModTimeNanos: 123, Width: 800, Height: 600, Duration: 2}, nil, true)
			if doc.ClockTrusted == failClose || (failClose && doc.State != "disabled") || (!failClose && doc.State != "interrupted") {
				t.Fatalf("late input owner outcome was lost: %+v result=%+v", doc, s.result)
			}
		})
	}
	base := time.Now()
	z := &recordingZoomCapture{collector: recordingZoomCollector{base: base, region: PointRect{W: 800, H: 600}}}
	z.finishInput(base)
	if z.bindSession(newRecordingClickSession(990, clickTestPolicy())) {
		t.Fatal("encoder finished before first UI dispatch but hooks still bound")
	}
}
