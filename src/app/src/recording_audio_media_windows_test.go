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

func audioMediaRun(t *testing.T, exe string, args ...string) []byte {
	t.Helper()
	cmd := exec.Command(exe, args...)
	hideCommandWindow(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	if err != nil {
		t.Fatalf("offline command: %v\n%s", err, stderr.String())
	}
	return b
}

func audioMediaVideo(t *testing.T, ff, probe, video string, mic bool) recordingJoinPart {
	t.Helper()
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y", "-f", "lavfi", "-i", "testsrc2=s=180x120:r=30:d=2"}
	if mic {
		args = append(args, "-f", "lavfi", "-i", `aevalsrc=if(between(t\,0.9\,0.94)\,0.5*sin(2*PI*1300*t)\,0):s=48000:d=1.8`, "-filter:a", "asetpts=PTS+0.2/TB", "-c:a", "aac")
	}
	args = append(args, "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-bf", "0", video)
	audioMediaRun(t, ff, args...)
	info, err := probeRecordingJoinPart(context.Background(), probe, video)
	if err != nil {
		t.Fatal(err)
	}
	if info.source.FirstPTS != 0 {
		t.Fatal(info.source.FirstPTS)
	}
	return info
}

func audioMediaRaw(t *testing.T, path string, f recordingAudioFormat, duration float64, silent bool) {
	t.Helper()
	b := make([]byte, int(duration*float64(f.Rate))*f.BlockAlign)
	for frame := 0; frame < len(b)/f.BlockAlign; frame++ {
		sec := float64(frame) / float64(f.Rate)
		v := 0.0
		if !silent && sec >= .5 && sec < .54 {
			v = .5 * math.Sin(2*math.Pi*700*sec)
		}
		for ch := 0; ch < f.Channels; ch++ {
			i := frame*f.BlockAlign + ch*f.ContainerBits/8
			if f.Float {
				binary.LittleEndian.PutUint32(b[i:], math.Float32bits(float32(v)))
			} else if f.ContainerBits == 8 {
				b[i] = byte(128 + int(v*127))
			} else {
				binary.LittleEndian.PutUint16(b[i:], uint16(int16(v*32767)))
			}
		}
	}
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
}

func audioMediaRMS(data []byte, at, duration float64) float64 {
	from, to := int(at*48000), int((at+duration)*48000)
	sum := 0.0
	for i := from; i < to && i*4+4 <= len(data); i++ {
		v := float64(math.Float32frombits(binary.LittleEndian.Uint32(data[i*4:])))
		sum += v * v
	}
	return math.Sqrt(sum / float64(to-from))
}

func TestRecordingAudioMuxSyntheticAlignment(t *testing.T) {
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	if ff == "" || probe == "" {
		t.Fatal("offline media tools required")
	}
	for _, c := range []struct {
		name           string
		rate, ch, bits int
		float          bool
		mask           uint32
		offset         float64
		mic, silent    bool
	}{
		{"preroll-44100-mic", 44100, 2, 16, false, 3, .2, true, false},
		{"late-float-48000", 48000, 2, 32, true, 3, -.2, false, false},
		{"surround-float", 48000, 6, 32, true, 0x3f, .2, false, false},
		{"unsigned-silence", 8000, 1, 8, false, 0, 0, false, true},
		{"empty-packet-stream", 48000, 2, 32, true, 3, .3, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			video := filepath.Join(dir, "video.mp4")
			info := audioMediaVideo(t, ff, probe, video, c.mic)
			before := audioMediaRun(t, ff, "-v", "error", "-i", video, "-map", "0:v:0", "-f", "framemd5", "-")
			ptsBefore := audioMediaRun(t, probe, "-v", "error", "-select_streams", "v:0", "-show_entries", "packet=pts,dts,duration", "-of", "csv=p=0", video)
			f := recordingAudioFormat{Rate: c.rate, Channels: c.ch, ContainerBits: c.bits, ValidBits: c.bits, BlockAlign: c.ch * c.bits / 8, Float: c.float, ChannelMask: c.mask}
			raw := filepath.Join(dir, "audio.raw")
			audioMediaRaw(t, raw, f, 2.5, c.silent)
			if c.name == "empty-packet-stream" {
				file, err := os.Create(raw)
				if err != nil {
					t.Fatal(err)
				}
				if err = f.silence(file, 1); err != nil {
					t.Fatal(err)
				}
				if err = file.Close(); err != nil {
					t.Fatal(err)
				}
			}
			base := time.Now()
			a := &recordingAudioCapture{path: raw, format: f, anchor: recordingAudioAnchor{at: base}}
			if err := muxRecordingAudio(context.Background(), ff, probe, video, a, info, base.Add(time.Duration(c.offset*float64(time.Second))), base.Add(3*time.Second)); err != nil {
				t.Fatal(err)
			}
			after := audioMediaRun(t, ff, "-v", "error", "-i", video, "-map", "0:v:0", "-f", "framemd5", "-")
			ptsAfter := audioMediaRun(t, probe, "-v", "error", "-select_streams", "v:0", "-show_entries", "packet=pts,dts,duration", "-of", "csv=p=0", video)
			if !bytes.Equal(before, after) || !bytes.Equal(ptsBefore, ptsAfter) {
				t.Fatal("video frames or PTS changed by audio mux")
			}
			durationText := audioMediaRun(t, probe, "-v", "error", "-select_streams", "a:0", "-show_entries", "stream=duration", "-of", "default=nw=1:nk=1", video)
			channelsText := audioMediaRun(t, probe, "-v", "error", "-select_streams", "a:0", "-show_entries", "stream=sample_rate,channels", "-of", "csv=p=0", video)
			if strings.TrimSpace(string(channelsText)) != "48000,2" {
				t.Fatalf("final audio not 48k stereo: %s", channelsText)
			}
			duration, err := strconv.ParseFloat(strings.TrimSpace(string(durationText)), 64)
			if err != nil || math.Abs(duration-info.duration) > 1.0/48000+1e-6 {
				t.Fatalf("audio end duration=%s vs %.9f", durationText, info.duration)
			}
			decoded := audioMediaRun(t, ff, "-v", "error", "-i", video, "-map", "0:a:0", "-ac", "1", "-ar", "48000", "-f", "f32le", "-")
			if c.silent {
				if audioMediaRMS(decoded, 0, 1.9) > .0001 {
					t.Fatal("unsigned silence became audible")
				}
			} else {
				expected := .5 - c.offset
				if audioMediaRMS(decoded, expected+.006, .025) < .04 || audioMediaRMS(decoded, expected-.08, .04) > .01 || audioMediaRMS(decoded, expected+.09, .04) > .01 {
					t.Fatalf("system pulse alignment: %.3f", expected)
				}
			}
			if c.mic && (audioMediaRMS(decoded, 1.105, .025) < .04 || audioMediaRMS(decoded, .91, .02) > .01) {
				t.Fatal("mic leading PTS lost or pulse shifted")
			}
			final, err := probeRecordingJoinPart(context.Background(), probe, video)
			if err != nil {
				t.Fatal(err)
			}
			z := newRecordingZoomCapture(video, PointRect{W: 180, H: 120}, base)
			z.stderr.input, z.stderr.encoder = recordingPacketPTS{base.UnixNano() / 1000, 1, 1000000}, recordingPacketPTS{0, 1, 30}
			z.stderr.inputSeen, z.stderr.encoderSeen, z.stderr.inputOK, z.stderr.encoderOK = true, true, true, true
			if err = finalizeRecordingAudioZoom(context.Background(), z, final.source, base.Add(2*time.Second), false, true); err != nil {
				t.Fatal(err)
			}
			var doc ZoomSidecar
			b, err := os.ReadFile(ZoomSidecarPath(video))
			if err != nil {
				t.Fatal(err)
			}
			if err = json.Unmarshal(b, &doc); err != nil {
				t.Fatal(err)
			}
			if doc.Source.Bytes != final.source.Bytes || doc.Source.ModTimeNanos != final.source.ModTimeNanos || !doc.ClockTrusted {
				t.Fatal("sidecar retained pre-mux file identity")
			}
		})
	}
}

func TestRecordingAudioMuxCancellationPreservesOwnedFiles(t *testing.T) {
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	dir := t.TempDir()
	video := filepath.Join(dir, "video.mp4")
	info := audioMediaVideo(t, ff, probe, video, false)
	f := recordingAudioFormat{Rate: 48000, Channels: 2, ContainerBits: 32, ValidBits: 32, BlockAlign: 8, Float: true, ChannelMask: 3}
	raw := filepath.Join(dir, "audio.raw")
	audioMediaRaw(t, raw, f, 2, false)
	before, err := os.ReadFile(video)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now()
	a := &recordingAudioCapture{path: raw, format: f, anchor: recordingAudioAnchor{at: base}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err = muxRecordingAudio(ctx, ff, probe, video, a, info, base, base.Add(time.Second)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	after, err := os.ReadFile(video)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("cancel damaged original video")
	}
	files, err := filepath.Glob(filepath.Join(dir, ".cliprec-audio-*.mp4"))
	if err != nil || len(files) != 0 {
		t.Fatal("cancel left stage file", files)
	}
	if _, err = os.Stat(raw); err != nil {
		t.Fatal("mux removed recoverable raw", err)
	}
}

func TestRecordingAudioMuxRejectsUnsafeArguments(t *testing.T) {
	for _, d := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		if _, err := recordingAudioMuxArgs("v", "r", "s", recordingAudioFormat{Rate: 48000}, 0, d, 0, false); err == nil {
			t.Fatal(fmt.Sprint("accepted duration ", d))
		}
	}
}

func TestRecordingAudioMuxNinePartJoinKeepsVideoBoundaries(t *testing.T) {
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	dir := t.TempDir()
	part := recordingJoinMediaFixture(t, ff, probe, dir, 0, 4, true)
	f := recordingAudioFormat{Rate: 44100, Channels: 2, ContainerBits: 16, ValidBits: 16, BlockAlign: 4, ChannelMask: 3}
	raw := filepath.Join(dir, "system.raw")
	audioMediaRaw(t, raw, f, .5, true)
	base := time.Now()
	a := &recordingAudioCapture{path: raw, format: f, anchor: recordingAudioAnchor{at: base}}
	if err := muxRecordingAudio(context.Background(), ff, probe, part.video, a, part, base, base.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	final, err := probeRecordingJoinPart(context.Background(), probe, part.video)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(ZoomSidecarPath(part.video))
	if err != nil {
		t.Fatal(err)
	}
	var doc ZoomSidecar
	if err = json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	doc.Source = final.source
	if err = WriteZoomSidecar(part.video, doc); err != nil {
		t.Fatal(err)
	}
	paths := make([]string, 9)
	for i := range paths {
		if i == 0 {
			paths[i] = part.video
			continue
		}
		paths[i] = filepath.Join(dir, fmt.Sprintf(".part-copy-%d.mp4", i))
		content, err := os.ReadFile(part.video)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(paths[i], content, 0600); err != nil {
			t.Fatal(err)
		}
		copyInfo, err := probeRecordingJoinPart(context.Background(), probe, paths[i])
		if err != nil {
			t.Fatal(err)
		}
		doc.Source = copyInfo.source
		if err = WriteZoomSidecar(paths[i], doc); err != nil {
			t.Fatal(err)
		}
	}
	output := filepath.Join(dir, "nine.mp4")
	if err = joinRecordingPartsContext(context.Background(), ff, probe, paths, output); err != nil {
		t.Fatal(err)
	}
	times, _ := recordingJoinMediaFrames(t, ff, probe, output)
	if len(times) != 36 {
		t.Fatalf("9part frame count %d", len(times))
	}
	for i, value := range times {
		expected := float64(i) * 1001 / 30000
		if math.Abs(value-expected) > .000025 {
			t.Fatalf("frame %d shifted %.9f", i, value-expected)
		}
	}
	joined, err := probeRecordingJoinPart(context.Background(), probe, output)
	if err != nil || math.Abs(joined.duration-part.duration*9) > .000025 || !joined.audio {
		t.Fatalf("9part total %+v %v", joined, err)
	}
	b, err = os.ReadFile(ZoomSidecarPath(output))
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Events) != 18 || !sameZoomSource(doc.Source, joined.source) {
		t.Fatal("9part sidecar identity or event offsets failed")
	}
}

func TestRecordingAudioDualIndependentOffsetsAndPeakProtection(t *testing.T) {
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	for _, mode := range []string{"independent-offsets", "one-active", "same-phase-loud", "float-overrange"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			video := filepath.Join(dir, "video.mp4")
			info := audioMediaVideo(t, ff, probe, video, false)
			before := audioMediaRun(t, ff, "-v", "error", "-i", video, "-map", "0:v:0", "-f", "framemd5", "-")
			ptsBefore := audioMediaRun(t, probe, "-v", "error", "-select_streams", "v:0", "-show_entries", "packet=pts,dts,duration", "-of", "csv=p=0", video)
			base := time.Now()
			firstUTC := base.Add(200 * time.Millisecond)
			system := &recordingAudioCapture{source: recordingAudioSystem, path: filepath.Join(dir, "system.raw"), anchor: recordingAudioAnchor{at: base}, format: recordingAudioFormat{Rate: 48000, Channels: 2, ContainerBits: 32, ValidBits: 32, BlockAlign: 8, Float: true, ChannelMask: 3}}
			mic := &recordingAudioCapture{source: recordingAudioMicrophone, path: filepath.Join(dir, "mic.raw"), anchor: recordingAudioAnchor{at: base.Add(400 * time.Millisecond)}, format: recordingAudioFormat{Rate: 44100, Channels: 1, ContainerBits: 16, ValidBits: 16, BlockAlign: 2}}
			if mode == "independent-offsets" {
				audioMediaRaw(t, system.path, system.format, 2.5, false)
				audioMediaRaw(t, mic.path, mic.format, 2.5, false)
			} else {
				mic.anchor = system.anchor
				mic.format = system.format
				for i, a := range []*recordingAudioCapture{system, mic} {
					amp := .35
					if mode == "same-phase-loud" {
						amp = .9
					}
					if mode == "float-overrange" {
						amp = 1.2
					}
					if mode == "one-active" && i == 1 {
						amp = 0
					}
					b := make([]byte, 48000*5/2*8)
					for frame := 0; frame < len(b)/8; frame++ {
						v := float32(amp * math.Sin(2*math.Pi*700*float64(frame)/48000))
						binary.LittleEndian.PutUint32(b[frame*8:], math.Float32bits(v))
						binary.LittleEndian.PutUint32(b[frame*8+4:], math.Float32bits(v))
					}
					if err := os.WriteFile(a.path, b, 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			inputs := []recordingAudioMuxInput{}
			for _, a := range []*recordingAudioCapture{system, mic} {
				offset, err := a.anchor.videoOffset(firstUTC, base.Add(3*time.Second))
				if err != nil {
					t.Fatal(err)
				}
				inputs = append(inputs, recordingAudioMuxInput{path: a.path, format: a.format, offsetSeconds: offset.Seconds()})
			}
			args, err := recordingAudioSourcesMuxArgs(video, filepath.Join(dir, "unused.mp4"), inputs, info.duration, 0, false)
			if err != nil {
				t.Fatal(err)
			}
			mapAt := 0
			for i, v := range args {
				if v == "-map" {
					mapAt = i
					break
				}
			}
			pcmArgs := append(append([]string(nil), args[:mapAt]...), "-map", "[a]", "-c:a", "pcm_f32le", "-f", "f32le", "-")
			pcm := audioMediaRun(t, ff, pcmArgs...)
			if len(pcm) != 96000*8 {
				t.Fatalf("mixed PCM target frames: %d", len(pcm)/8)
			}
			peak := 0.0
			for i := 0; i < len(pcm); i += 4 {
				v := math.Abs(float64(math.Float32frombits(binary.LittleEndian.Uint32(pcm[i:]))))
				if math.IsNaN(v) || math.IsInf(v, 0) {
					t.Fatal("mixed nonfinite PCM")
				}
				peak = math.Max(peak, v)
			}
			if peak > .95002 {
				t.Fatalf("limiter peak %.8f", peak)
			}
			if mode == "one-active" && math.Abs(peak-.35) > .001 {
				t.Fatalf("single active source gain changed %.8f", peak)
			}
			if err = muxRecordingAudioSources(context.Background(), ff, probe, video, []*recordingAudioCapture{system, mic}, info, firstUTC, base.Add(3*time.Second)); err != nil {
				t.Fatal(err)
			}
			after := audioMediaRun(t, ff, "-v", "error", "-i", video, "-map", "0:v:0", "-f", "framemd5", "-")
			ptsAfter := audioMediaRun(t, probe, "-v", "error", "-select_streams", "v:0", "-show_entries", "packet=pts,dts,duration", "-of", "csv=p=0", video)
			if !bytes.Equal(before, after) || !bytes.Equal(ptsBefore, ptsAfter) {
				t.Fatal("dual-source mux changed video")
			}
			decodeChannels := "2"
			if mode == "independent-offsets" {
				decodeChannels = "1"
			}
			decoded := audioMediaRun(t, ff, "-v", "error", "-i", video, "-map", "0:a:0", "-ac", decodeChannels, "-ar", "48000", "-f", "f32le", "-")
			if mode == "independent-offsets" {
				for _, at := range []float64{.306, .706} {
					if audioMediaRMS(decoded, at, .025) < .04 {
						t.Fatalf("independent pulse missing at %.3f", at)
					}
				}
				if audioMediaRMS(decoded, .51, .04) > .01 {
					t.Fatal("default-mic pulse lost its independent delay")
				}
			} else {
				decodedPeak := 0.0
				for i := 0; i < len(decoded); i += 4 {
					v := math.Abs(float64(math.Float32frombits(binary.LittleEndian.Uint32(decoded[i:]))))
					if !finiteZoom(v) {
						t.Fatal("AAC decoded nonfinite")
					}
					decodedPeak = math.Max(decodedPeak, v)
				}
				if decodedPeak > 1.08 {
					t.Fatalf("AAC decoder peak %.8f", decodedPeak)
				}
				if audioMediaRMS(decoded, 1.97*2, .02*2) < .03 {
					t.Fatal("limiter latency compensation lost audio tail")
				}
			}
		})
	}
}
