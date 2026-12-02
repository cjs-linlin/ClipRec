//go:build windows

package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Opt-in, same-file before/after measurement. Never captures the desktop or
// changes the supplied recording. Fixtures and outputs stay in the test cache.
func BenchmarkRecordingStopPipeline(b *testing.B) {
	source := os.Getenv("CLIPREC_STARTUP_BENCHMARK_VIDEO")
	if source == "" {
		b.Skip("set CLIPREC_STARTUP_BENCHMARK_VIDEO to an existing offline fixture")
	}
	data, err := os.ReadFile(source)
	if err != nil {
		b.Fatal(err)
	}
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	var finalTime, joinTime time.Duration
	for i := 0; i < b.N; i++ {
		dir := b.TempDir()
		part, output := filepath.Join(dir, ".part.mp4"), filepath.Join(dir, "final.mp4")
		if err := os.WriteFile(part, data, 0600); err != nil {
			b.Fatal(err)
		}
		if err := reserveRecordingFiles(output); err != nil {
			b.Fatal(err)
		}
		z := newRecordingZoomCapture(part, PointRect{W: 2, H: 2}, time.Now())
		p := &nativeRecordingPart{zoom: z, probe: probe, video: part, started: true}
		start := time.Now()
		result := p.finish(time.Now(), false)
		finalTime += time.Since(start)
		if result.err != nil {
			b.Fatal(result.err)
		}
		start = time.Now()
		if err := joinReservedRecordingPartsCachedContext(context.Background(), ff, probe, []recordingJoinPart{p.metadata}, output); err != nil {
			b.Fatal(err)
		}
		joinTime += time.Since(start)
	}
	b.ReportMetric(float64(finalTime.Microseconds())/float64(b.N)/1000, "finalize-ms")
	b.ReportMetric(float64(joinTime.Microseconds())/float64(b.N)/1000, "join-ms")
}

func BenchmarkEditorZoomPrefetch(b *testing.B) {
	video := os.Getenv("CLIPREC_STARTUP_BENCHMARK_VIDEO")
	if video == "" {
		b.Skip("offline fixture not supplied")
	}
	for i := 0; i < b.N; i++ {
		path, cleanup := prefetchEditorZoom(video, findProgram("ffprobe"))
		if path == "" {
			b.Skip("fixture has no events sidecar")
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			if _, err := os.Stat(path); err == nil {
				break
			}
			if time.Now().After(deadline) {
				cleanup()
				b.Fatal("prefetch timed out")
			}
			time.Sleep(time.Millisecond)
		}
		cleanup()
	}
}

// Offline q->Wait timings: same source at unrestricted decode speed, without
// desktop capture. Compare the actual before/after capture encoder settings.
func BenchmarkRecordingEncoderFinalize(b *testing.B) {
	source := os.Getenv("CLIPREC_STARTUP_BENCHMARK_VIDEO")
	if source == "" {
		b.Skip("offline fixture not supplied")
	}
	for _, tc := range []struct {
		name  string
		flags []string
	}{
		{"before", []string{"-c:v", "libx264", "-preset", "ultrafast", "-crf", "23", "-pix_fmt", "yuv420p"}},
		{"after", recordingVideoCompatibilityArgs()},
	} {
		b.Run(tc.name, func(b *testing.B) {
			var elapsed time.Duration
			for i := 0; i < b.N; i++ {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				args := []string{"-v", "error", "-y", "-stats_period", "0.05", "-progress", "pipe:1", "-stream_loop", "-1", "-i", source, "-map", "0:v:0", "-an", "-threads", "2"}
				args = append(args, tc.flags...)
				args = append(args, filepath.Join(b.TempDir(), "offline.mp4"))
				cmd := exec.CommandContext(ctx, findProgram("ffmpeg"), args...)
				hideCommandWindow(cmd)
				stdin, err := cmd.StdinPipe()
				if err != nil {
					cancel()
					b.Fatal(err)
				}
				stdout, err := cmd.StdoutPipe()
				if err != nil {
					cancel()
					b.Fatal(err)
				}
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				if err = cmd.Start(); err != nil {
					cancel()
					b.Fatal(err)
				}
				scanner := bufio.NewScanner(stdout)
				stopped := false
				var start time.Time
				for scanner.Scan() {
					if value, ok := strings.CutPrefix(scanner.Text(), "out_time_us="); ok {
						micros, _ := strconv.ParseInt(value, 10, 64)
						if micros >= 23000000 {
							start = time.Now()
							_, err = stdin.Write([]byte("q\n"))
							stopped = true
							break
						}
					}
				}
				_, _ = io.Copy(io.Discard, stdout)
				waitErr := cmd.Wait()
				_ = stdin.Close()
				cancel()
				if !stopped || err != nil || waitErr != nil {
					b.Fatalf("offline stop: %t %v %v %s", stopped, err, waitErr, stderr.String())
				}
				elapsed += time.Since(start)
			}
			b.ReportMetric(float64(elapsed.Microseconds())/float64(b.N)/1000, "stop-ms")
		})
	}
}
