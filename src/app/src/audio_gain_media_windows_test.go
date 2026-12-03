//go:build windows

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func audioGainTestDirectory(t *testing.T) string {
	t.Helper()
	root, _ := filepath.Abs(filepath.Join("..", "..", "..", "tests", ".cache", "volume-backend"))
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(root, t.Name()+"-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func audioGainTestCommand(t *testing.T, program string, args ...string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	var output bytes.Buffer
	if _, err := audioGainCommand(ctx, program, &output, args...); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func audioGainTestMedia(t *testing.T, dir, name, audio string) string {
	t.Helper()
	path := filepath.Join(dir, name+".mp4")
	args := []string{"-v", "error", "-nostdin", "-y", "-f", "lavfi", "-i", "testsrc2=s=160x90:r=30:d=1.4"}
	if audio != "" {
		args = append(args, "-f", "lavfi", "-i", audio)
	}
	args = append(args, "-c:v", "libx264", "-pix_fmt", "yuv420p", "-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709")
	if audio != "" {
		args = append(args, "-c:a", "aac", "-b:a", "192k")
	}
	args = append(args, path)
	audioGainTestCommand(t, findProgram("ffmpeg"), args...)
	return path
}

func TestAudioGainPrepareCasesAndCancellation(t *testing.T) {
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	if ff == "" || probe == "" {
		t.Fatal("bundled FFmpeg and ffprobe required")
	}
	dir := audioGainTestDirectory(t)
	for _, tc := range []struct {
		name, audio string
		wantProxy   bool
		wantAudio   bool
	}{
		{"no-audio", "", false, false},
		{"silent", "anullsrc=r=48000:cl=stereo:d=1.4", false, true},
		{"high-peak", "aevalsrc=0.98*sin(2*PI*1000*t):s=48000:d=1.4", false, true},
		{"quiet", "aevalsrc=0.01*sin(2*PI*1000*t):s=48000:d=1.4", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := audioGainTestMedia(t, dir, tc.name, tc.audio)
			original, _ := os.ReadFile(source)
			output := filepath.Join(dir, tc.name+"-proxy.mp4")
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			result, err := prepareAudioGain(ctx, AudioPrepareJob{source, output}, ff, probe)
			if err != nil || result.HasAudio != tc.wantAudio || (result.PlaybackPath != result.Source) != tc.wantProxy {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if tc.wantProxy {
				peak, err := audioGainTruePeak(ctx, ff, output)
				if err != nil || peak > -1 || result.BaseGain != 8 || result.MaxGain != 8 {
					t.Fatalf("unsafe proxy %+v peak=%g err=%v", result, peak, err)
				}
			} else if result.BaseGain != 1 || result.MaxGain != 1 {
				t.Fatal(result)
			}
			after, _ := os.ReadFile(source)
			if sha256.Sum256(original) != sha256.Sum256(after) {
				t.Fatal("original changed")
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := prepareAudioGain(ctx, AudioPrepareJob{filepath.Join(dir, "quiet.mp4"), filepath.Join(dir, "cancelled.mp4")}, ff, probe)
	if err != nil || result.BaseGain != 1 || !strings.Contains(result.Warning, "canceled") {
		t.Fatalf("cancel fallback %+v %v", result, err)
	}
	ctx, cancel = context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err = audioGainCommand(ctx, ff, nil, "-v", "error", "-nostdin", "-re", "-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo", "-f", "null", "-")
	if err == nil || time.Since(started) > 3*time.Second {
		t.Fatalf("child was not cancelled and waited: %s, %v", time.Since(started), err)
	}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".audio-prepare-") {
			t.Fatal("owned stage leaked:", entry.Name())
		}
	}
}

func TestAudioGainExportsTempoZoomAndZero(t *testing.T) {
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	dir := audioGainTestDirectory(t)
	source := audioGainTestMedia(t, dir, "quiet", "aevalsrc=0.01*sin(2*PI*1000*t):s=48000:d=1.4")
	segments := []Segment{{.1, .5}, {.7, 1.3}}
	program := mustCompileZoom(t, []ZoomEvent{{Kind: "down", Time: .2, X: .5, Y: .5}, {Kind: "up", Time: .8}}, 1.4)
	program.Width, program.Height = 160, 90
	for _, speed := range []float64{.5, 1, 2} {
		unityRMS := 0.0
		for _, gain := range []float64{0, 1, 8} {
			output := filepath.Join(dir, fmt.Sprintf("gain%g-speed%g.mp4", gain, speed))
			if err := runExportWithZoom(ff, source, output, segments, speed, 0, 0, true, nil, &program, gain); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			info, err := audioGainProbe(ctx, probe, output)
			cancel()
			want, _ := exportLogicalDuration(segments, speed)
			if err != nil || math.Abs(info.duration()-want) > .034 {
				t.Fatalf("AV duration speed%g gain%g: %+v %v", speed, gain, info, err)
			}
			pcm := audioGainTestCommand(t, ff, "-v", "error", "-nostdin", "-i", output, "-map", "0:a:0", "-f", "f64le", "-acodec", "pcm_f64le", "-")
			peak := 0.0
			energy := 0.0
			for offset := 0; offset+8 <= len(pcm); offset += 8 {
				sample := math.Float64frombits(binary.LittleEndian.Uint64(pcm[offset:]))
				peak = math.Max(peak, math.Abs(sample))
				energy += sample * sample
			}
			rms := math.Sqrt(energy / float64(len(pcm)/8))
			if gain == 1 {
				unityRMS = rms
			} else if gain == 8 && math.Abs(rms/unityRMS-8) > .15 {
				t.Fatalf("gain is not linear: RMS ratio=%g speed=%g", rms/unityRMS, speed)
			}
			if gain == 0 && peak != 0 || gain > 0 && peak <= 0 || peak >= 1 {
				t.Fatalf("decoded sample clipping/zero gain=%g peak=%g", gain, peak)
			}
			if gain > 1 {
				ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
				truePeak, err := audioGainTruePeak(ctx, ff, output)
				cancel()
				if err != nil || truePeak > -1 {
					t.Fatalf("AAC true peak=%g err=%v", truePeak, err)
				}
			}
		}
	}
	noAudioSource := audioGainTestMedia(t, dir, "no-audio", "")
	for _, tc := range []struct {
		source string
		mute   bool
	}{{source, true}, {noAudioSource, false}} {
		job := ExportJob{Source: tc.source, Output: filepath.Join(dir, fmt.Sprintf("mute-%t.mp4", tc.mute)), Segments: segments, Speed: 1, Mute: tc.mute}
		data, _ := json.Marshal(job)
		jobPath := filepath.Join(dir, "mute-job.json")
		_ = os.WriteFile(jobPath, data, 0600)
		if err := renderJob(jobPath); err != nil {
			t.Fatal(err)
		}
		has, err := hasAudio(probe, job.Output)
		if err != nil || has {
			t.Fatalf("mute manufactured audio: %v %v", has, err)
		}
	}
}

func TestAudioGainCLIHelper(t *testing.T) {
	if os.Getenv("CLIPREC_AUDIO_GAIN_CLI_HELPER") != "1" {
		return
	}
	if err := runAudioPrepareCLI(os.Getenv("CLIPREC_AUDIO_GAIN_CLI_JOB"), os.Stdin); err != nil {
		t.Fatal(err)
	}
}

func TestAudioGainNearCeilingAAC(t *testing.T) {
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	dir := audioGainTestDirectory(t)
	source := audioGainTestMedia(t, dir, "near-ceiling", "aevalsrc=0.56*sin(2*PI*997*t):s=48000:d=1.4")
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	result, err := prepareAudioGain(ctx, AudioPrepareJob{source, filepath.Join(dir, "proxy.mp4")}, ff, probe)
	if err != nil || result.PlaybackPath == result.Source || result.BaseGain <= 1 {
		t.Fatalf("near ceiling: %+v %v", result, err)
	}
	for _, speed := range []float64{.5, 1, 2} {
		output := filepath.Join(dir, fmt.Sprintf("near-ceiling-%g.mp4", speed))
		if err := runExport(ff, source, output, []Segment{{.1, .5}, {.7, 1.3}}, speed, 0, 0, true, nil, result.MaxGain); err != nil {
			t.Fatal(err)
		}
		peak, err := audioGainTruePeak(ctx, ff, output)
		t.Logf("near ceiling base=%g max=%g speed=%g true peak=%g", result.BaseGain, result.MaxGain, speed, peak)
		if err != nil || peak > -1 {
			t.Fatalf("AAC ceiling exceeded: %g %v", peak, err)
		}
	}
}

func TestAudioGainCLIParentEOFAndAtomicResult(t *testing.T) {
	dir := audioGainTestDirectory(t)
	source := audioGainTestMedia(t, dir, "source", "aevalsrc=0.01*sin(2*PI*1000*t):s=48000:d=1.4")
	for _, cancelEarly := range []bool{false, true} {
		jobPath := filepath.Join(dir, fmt.Sprintf("prepare-%t.json", cancelEarly))
		data, _ := json.Marshal(AudioPrepareJob{source, filepath.Join(dir, fmt.Sprintf("proxy-%t.mp4", cancelEarly))})
		if err := os.WriteFile(jobPath, data, 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestAudioGainCLIHelper$")
		hideCommandWindow(cmd)
		cmd.Env = append(os.Environ(), "CLIPREC_AUDIO_GAIN_CLI_HELPER=1", "CLIPREC_AUDIO_GAIN_CLI_JOB="+jobPath)
		input, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		var diagnostic bytes.Buffer
		cmd.Stdout, cmd.Stderr = &diagnostic, &diagnostic
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if cancelEarly {
			_ = input.Close()
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("CLI: %v %s", err, diagnostic.String())
			}
		case <-time.After(8 * time.Second):
			_ = cmd.Process.Kill()
			<-done
			t.Fatal("CLI did not cooperate with EOF within eight seconds")
		}
		_ = input.Close()
		data, err = os.ReadFile(jobPath + ".result.json")
		var result AudioPrepareResult
		if err != nil || json.Unmarshal(data, &result) != nil || result.PolicyVersion != 1 || result.SourceBytes == 0 {
			t.Fatalf("missing atomic result: %v %s", err, data)
		}
		if cancelEarly && (result.BaseGain != 1 || result.PlaybackPath != result.Source || result.Warning == "") || !cancelEarly && result.BaseGain != 8 {
			t.Fatalf("unexpected CLI state: %+v", result)
		}
	}
}

func TestAudioGainRealQuietLinearProxy(t *testing.T) {
	source := os.Getenv("CLIPREC_AUDIO_GAIN_REAL_SOURCE")
	if source == "" {
		t.Skip("set explicit read-only real fixture path to verify the user's quiet recording")
	}
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	dir := audioGainTestDirectory(t)
	before, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	started := time.Now()
	result, err := prepareAudioGain(ctx, AudioPrepareJob{source, filepath.Join(dir, "proxy.mp4")}, ff, probe)
	t.Logf("linear preparation elapsed=%s result=%+v", time.Since(started), result)
	if err != nil || result.BaseGain != 8 || result.MaxGain != 8 || result.PlaybackPath == result.Source {
		t.Fatalf("real quiet prepare %+v %v", result, err)
	}
	peak, err := audioGainTruePeak(ctx, ff, result.PlaybackPath)
	if err != nil || peak > -1 {
		t.Fatalf("linear proxy peak=%g err=%v", peak, err)
	}
	for _, speed := range []float64{.5, 1, 2} {
		output := filepath.Join(dir, fmt.Sprintf("gain8-speed%g.mp4", speed))
		if err := runExport(ff, source, output, []Segment{{0, result.Duration}}, speed, 0, 0, true, nil, 8); err != nil {
			t.Fatal(err)
		}
		peak, err := audioGainTruePeak(ctx, ff, output)
		t.Logf("real gain=8 speed=%g decoded true peak=%g", speed, peak)
		if err != nil || peak > -1 {
			t.Fatalf("export true peak=%g err=%v", peak, err)
		}
	}
	after, _ := os.ReadFile(source)
	if sha256.Sum256(before) != sha256.Sum256(after) {
		t.Fatal("user original changed")
	}
}
