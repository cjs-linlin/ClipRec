//go:build windows

package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func zoomExportMediaDirectory(t *testing.T) string {
	t.Helper()
	root := filepath.Join("..", "..", "..", "tests", ".cache", "g3-stage45-20261201", "stage5-owned")
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	directory, err := os.MkdirTemp(root, strings.ReplaceAll(t.Name(), "/", "-")+"-")
	if err != nil {
		t.Fatal(err)
	}
	path, err := filepath.Abs(directory)
	if err != nil {
		t.Fatal(err)
	}
	t.Log("evidence:", path)
	return path
}

func zoomExportMediaCommand(t *testing.T, executable string, args ...string) []byte {
	t.Helper()
	cmd := exec.Command(executable, args...)
	hideCommandWindow(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		t.Fatalf("offline media command: %v\n%s", err, stderr.String())
	}
	return data
}

func zoomExportMediaEvidence(t *testing.T, path string, value any) {
	t.Helper()
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

// The same four AVExpr strings used by scale/crop are evaluated densely by
// FFmpeg itself. The fifth channel returns its actual binary64 t, avoiding a
// test-side assumption about how a rational media time was converted to double.
func TestZoomExportFFmpegViewportConformance(t *testing.T) {
	ff := findProgram("ffmpeg")
	if ff == "" {
		t.Fatal("offline FFmpeg is required")
	}
	directory := zoomExportMediaDirectory(t)
	type mismatch struct {
		Name     string       `json:"name"`
		Seconds  float64      `json:"seconds"`
		Got      [4]float64   `json:"ffmpeg"`
		Expected ZoomViewport `json:"expected"`
	}
	var failures []mismatch
	checked := 0
	for yi, y := range []float64{0, .5, .99} {
		for xi, x := range []float64{0, .5, .99} {
			name := fmt.Sprintf("anchor-%d-%d", xi, yi)
			program := mustCompileZoom(t, []ZoomEvent{{Kind: "down", Time: .1, X: x, Y: y}, {Kind: "up", Time: .4}}, .9)
			expressions, err := zoomExportViewportExpressions(program, Segment{0, .9})
			if err != nil {
				t.Fatal(err)
			}
			graph := "aevalsrc=exprs='" + strings.Join(expressions[:], "|") + "|t':s=1000:d=0.9:c=5.0[values]"
			path := filepath.Join(directory, name+".filter.txt")
			if err := os.WriteFile(path, []byte(graph), 0600); err != nil {
				t.Fatal(err)
			}
			data := zoomExportMediaCommand(t, ff, "-hide_banner", "-loglevel", "error", "-nostdin", "-/filter_complex", path, "-map", "[values]", "-c:a", "pcm_f64le", "-f", "f64le", "-")
			if len(data) != 900*5*8 {
				t.Fatalf("unexpected AVExpr probe length %d", len(data))
			}
			for offset := 0; offset < len(data); offset += 5 * 8 {
				var values [5]float64
				for i := range values {
					values[i] = math.Float64frombits(binary.LittleEndian.Uint64(data[offset+i*8:]))
				}
				view := EvaluateViewport(program, values[4])
				if values[0] != float64(view.Width) || values[1] != float64(view.Height) || values[2] != float64(view.X) || values[3] != float64(view.Y) {
					failures = append(failures, mismatch{name, values[4], [4]float64{values[0], values[1], values[2], values[3]}, view})
				}
				checked++
			}
		}
	}
	zoomExportMediaEvidence(t, filepath.Join(directory, "viewport-conformance.json"), struct {
		Checked  int        `json:"checked"`
		Failures []mismatch `json:"failures"`
	}{checked, failures})
	if len(failures) != 0 {
		t.Fatalf("FFmpeg viewport differs from shared model at %d/%d samples, first: %+v", len(failures), checked, failures[0])
	}
}

func zoomExportFrameTimes(t *testing.T, probe, video string) []float64 {
	t.Helper()
	data := zoomExportMediaCommand(t, probe, "-v", "error", "-select_streams", "v:0", "-show_frames", "-show_entries", "frame=best_effort_timestamp_time", "-of", "json", video)
	var info struct {
		Frames []struct {
			Time string `json:"best_effort_timestamp_time"`
		} `json:"frames"`
	}
	if err := json.Unmarshal(data, &info); err != nil {
		t.Fatal(err)
	}
	times := make([]float64, len(info.Frames))
	for i, frame := range info.Frames {
		value, err := strconv.ParseFloat(frame.Time, 64)
		if err != nil || !finiteZoom(value) || i > 0 && value <= times[i-1] {
			t.Fatalf("invalid presentation timestamp at %d: %q", i, frame.Time)
		}
		times[i] = value
	}
	return times
}

type zoomExportPacket struct {
	PTS      *int64 `json:"pts"`
	DTS      *int64 `json:"dts"`
	Duration *int64 `json:"duration"`
	Hash     string `json:"data_hash"`
}

type zoomExportPacketReport struct {
	Packets []zoomExportPacket `json:"packets"`
	Streams []struct {
		TimeBase string `json:"time_base"`
		Width    int    `json:"width"`
		Height   int    `json:"height"`
		Rate     string `json:"r_frame_rate"`
		Start    string `json:"start_time"`
		Duration string `json:"duration"`
	} `json:"streams"`
}

func zoomExportPackets(t *testing.T, probe, video string) (zoomExportPacketReport, float64) {
	t.Helper()
	data := zoomExportMediaCommand(t, probe, "-v", "error", "-select_streams", "v:0", "-show_packets", "-show_streams", "-show_data_hash", "sha256", "-show_entries", "packet=pts,dts,duration,data_hash:stream=time_base,width,height,r_frame_rate,start_time,duration", "-of", "json", video)
	var info zoomExportPacketReport
	if err := json.Unmarshal(data, &info); err != nil || len(info.Streams) != 1 {
		t.Fatalf("packet metadata: %v %s", err, data)
	}
	var numerator, denominator float64
	if _, err := fmt.Sscanf(info.Streams[0].TimeBase, "%f/%f", &numerator, &denominator); err != nil || numerator <= 0 || denominator <= 0 {
		t.Fatal("invalid packet timebase", info.Streams[0].TimeBase)
	}
	for i, packet := range info.Packets {
		if packet.PTS == nil || packet.DTS == nil || packet.Duration == nil || *packet.Duration <= 0 || packet.Hash == "" {
			t.Fatalf("invalid/NOPTS packet %d", i)
		}
	}
	return info, numerator / denominator
}

func TestZoomExportPacketDurationAndFPS(t *testing.T) {
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	if ff == "" || probe == "" {
		t.Fatal("offline FFmpeg and ffprobe are required")
	}
	directory := zoomExportMediaDirectory(t)
	source := filepath.Join(directory, "bframe-source.mp4")
	zoomExportMediaCommand(t, ff, "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=s=320x180:r=30:d=1.6", "-c:v", "libx264", "-bf", "3", "-pix_fmt", "yuv420p", source)
	segments := []Segment{{.137, .513}, {.613, 1.113}, {1.213, 1.547}}
	type row struct {
		FPS          int     `json:"fps"`
		Speed        float64 `json:"speed"`
		Frames       int     `json:"frames"`
		Duration     float64 `json:"logicalDuration"`
		PacketEnd    float64 `json:"packetEnd"`
		PresentedEnd float64 `json:"presentedEnd"`
		OutsidePTS   int     `json:"outsidePTS"`
		ChangedTails int     `json:"changedPacketDurations"`
		PayloadSame  bool    `json:"payloadSame"`
	}
	var rows []row
	defer func() { zoomExportMediaEvidence(t, filepath.Join(directory, "packet-duration-fps.json"), rows) }()
	for _, fps := range []int{24, 30, 60} {
		for _, speed := range []float64{.5, .75, 1, 1.25, 1.5, 2} {
			duration, _ := exportLogicalDuration(segments, speed)
			graph, err := buildExportFilterGraph(segments, speed, 0, fps, false, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(directory, fmt.Sprintf("fps%d-speed%g.txt", fps, speed))
			if err := os.WriteFile(path, []byte(graph), 0600); err != nil {
				t.Fatal(err)
			}
			baseline := filepath.Join(directory, fmt.Sprintf("fps%d-speed%g-baseline.mp4", fps, speed))
			output := filepath.Join(directory, fmt.Sprintf("fps%d-speed%g-final.mp4", fps, speed))
			zoomExportMediaCommand(t, ff, "-hide_banner", "-loglevel", "error", "-y", "-i", source, "-/filter_complex", path, "-map", "[outv]", "-an", "-fps_mode", "vfr", "-enc_time_base", "1:1000000", "-c:v", "libx264", "-preset", "veryfast", "-crf", "22", "-pix_fmt", "yuv420p", "-movflags", "+faststart", baseline)
			if err := runExportWithZoom(ff, source, output, segments, speed, 0, fps, false, nil, nil); err != nil {
				t.Fatal(err)
			}
			before, beforeTB := zoomExportPackets(t, probe, baseline)
			after, afterTB := zoomExportPackets(t, probe, output)
			result := row{FPS: fps, Speed: speed, Frames: len(after.Packets), Duration: duration, PayloadSame: true}
			start, _ := strconv.ParseFloat(after.Streams[0].Start, 64)
			streamDuration, err := strconv.ParseFloat(after.Streams[0].Duration, 64)
			if err != nil || !finiteZoom(streamDuration) {
				t.Fatal("MP4 presentation duration is unavailable")
			}
			result.PresentedEnd = start + streamDuration
			if beforeTB != afterTB || len(before.Packets) != len(after.Packets) {
				t.Fatal("BSF changed packet timebase or frame count")
			}
			for i, packet := range after.Packets {
				base := before.Packets[i]
				if *packet.PTS != *base.PTS || *packet.DTS != *base.DTS || packet.Hash != base.Hash {
					result.PayloadSame = false
				}
				if *packet.Duration != *base.Duration {
					result.ChangedTails++
				}
				if float64(*packet.PTS)*afterTB >= duration {
					result.OutsidePTS++
				}
				result.PacketEnd = math.Max(result.PacketEnd, float64(*packet.PTS+*packet.Duration)*afterTB)
			}
			rows = append(rows, result)
			t.Logf("fps=%d speed=%g frames=%d outsidePTS=%d presentedEnd-D=%.9f demuxPacketEnd-D=%.9f payloadSame=%v", fps, speed, result.Frames, result.OutsidePTS, result.PresentedEnd-duration, result.PacketEnd-duration, result.PayloadSame)
			// MP4 reconstructs packet durations from DTS intervals. Its edit-list
			// presentation end is authoritative for B-frame display boundaries.
			if result.OutsidePTS != 0 || result.PresentedEnd > duration+afterTB+1e-12 || result.PresentedEnd < duration-1.0/float64(fps)-afterTB {
				t.Fatal("FPS output includes a presentation frame beyond logical end")
			}
			if !result.PayloadSame {
				t.Fatal("BSF changed PTS/DTS or packet payload")
			}
			pixelsBefore := zoomExportMediaCommand(t, ff, "-v", "error", "-i", baseline, "-an", "-fps_mode", "passthrough", "-f", "rawvideo", "-pix_fmt", "yuv420p", "-threads", "1", "-")
			pixelsAfter := zoomExportMediaCommand(t, ff, "-v", "error", "-i", output, "-an", "-fps_mode", "passthrough", "-f", "rawvideo", "-pix_fmt", "yuv420p", "-threads", "1", "-")
			if !bytes.Equal(pixelsBefore, pixelsAfter) {
				t.Fatal("BSF changed decoded pixels")
			}
		}
	}
}

func TestZoomExportSourceRationalFrameMapping(t *testing.T) {
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	if ff == "" || probe == "" {
		t.Fatal("offline FFmpeg and ffprobe are required")
	}
	directory := zoomExportMediaDirectory(t)
	source := filepath.Join(directory, "source-60fps.mp4")
	zoomExportMediaCommand(t, ff, "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=s=320x180:r=60:d=1.8", "-c:v", "libx264", "-pix_fmt", "yuv420p", source)
	segments := []Segment{{.6, 1.1}, {1.35, 1.75}}
	program, err := CompileZoom([]ZoomEvent{{Kind: "down", Time: .1, X: .75, Y: .65}, {Kind: "up", Time: 1.3}}, 320, 180, 1.8)
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		Zoom           bool    `json:"zoom"`
		Speed          float64 `json:"speed"`
		Frames         int     `json:"frames"`
		MaxErrorMicros float64 `json:"maxRationalErrorMicros"`
	}
	var rows []row
	defer func() { zoomExportMediaEvidence(t, filepath.Join(directory, "source-rational-mapping.json"), rows) }()
	for _, enabled := range []bool{false, true} {
		for _, speed := range []float64{.5, .75, 1, 1.25, 1.5, 2} {
			var model *ZoomProgram
			if enabled {
				model = &program
			}
			output := filepath.Join(directory, fmt.Sprintf("zoom-%v-speed-%g.mp4", enabled, speed))
			if err := runExportWithZoom(ff, source, output, segments, speed, 0, 0, false, nil, model); err != nil {
				t.Fatal(err)
			}
			info, _ := zoomExportPackets(t, probe, output)
			sort.Slice(info.Packets, func(i, j int) bool { return *info.Packets[i].PTS < *info.Packets[j].PTS })
			if len(info.Packets) != 54 {
				t.Fatalf("source selected 54 frames; zoom=%v speed=%g exported %d", enabled, speed, len(info.Packets))
			}
			base, ok := new(big.Rat).SetString(info.Streams[0].TimeBase)
			if !ok {
				t.Fatal("invalid rational packet timebase")
			}
			var selected []int64
			for n := int64(0); n < 108; n++ {
				if n >= 36 && n < 66 || n >= 81 && n < 105 {
					selected = append(selected, n)
				}
			}
			result := row{Zoom: enabled, Speed: speed, Frames: len(info.Packets)}
			for i, packet := range info.Packets {
				if i > 0 && *packet.PTS <= *info.Packets[i-1].PTS {
					t.Fatal("mapped presentation times are not strictly increasing")
				}
				offset := big.NewRat(-3, 5)
				if selected[i] >= 81 {
					offset = big.NewRat(-17, 20)
				}
				expected := new(big.Rat).Add(big.NewRat(selected[i], 60), offset)
				expected.Quo(expected, new(big.Rat).SetFloat64(speed))
				actual := new(big.Rat).Mul(big.NewRat(*packet.PTS, 1), base)
				delta := new(big.Rat).Abs(new(big.Rat).Sub(actual, expected))
				micros, _ := new(big.Rat).Mul(delta, big.NewRat(1000000, 1)).Float64()
				result.MaxErrorMicros = math.Max(result.MaxErrorMicros, micros)
				if delta.Cmp(big.NewRat(1, 1000000)) > 0 {
					t.Fatalf("source rational mapping exceeded 1us: zoom=%v speed=%g frame=%d error=%g us", enabled, speed, i, micros)
				}
			}
			rows = append(rows, result)
			t.Logf("zoom=%v speed=%g frames=54 maxRationalError=%.9fus", enabled, speed, result.MaxErrorMicros)
		}
	}
}

func TestZoomExportBSFFrameCRC(t *testing.T) {
	ff := findProgram("ffmpeg")
	if ff == "" {
		t.Fatal("offline FFmpeg is required")
	}
	directory := zoomExportMediaDirectory(t)
	source := filepath.Join(directory, "crc-source.mp4")
	zoomExportMediaCommand(t, ff, "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=s=320x180:r=30:d=1.6", "-c:v", "libx264", "-bf", "3", "-pix_fmt", "yuv420p", source)
	segments := []Segment{{.137, .513}, {.613, 1.113}, {1.213, 1.547}}
	type packet struct {
		DTS, PTS, Duration int64
		CRC                string
	}
	parse := func(data []byte) []packet {
		var packets []packet
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Split(line, ",")
			if strings.HasPrefix(line, "#") || len(fields) < 6 {
				continue
			}
			var values [3]int64
			for i := range values {
				value, err := strconv.ParseInt(strings.TrimSpace(fields[i+1]), 10, 64)
				if err != nil {
					t.Fatal("invalid/NOPTS pre-mux packet", line)
				}
				values[i] = value
			}
			packets = append(packets, packet{values[0], values[1], values[2], strings.TrimSpace(fields[5])})
		}
		return packets
	}
	for _, fps := range []int{24, 30, 60} {
		const speed = 1.25
		duration, _ := exportLogicalDuration(segments, speed)
		graph, err := buildExportFilterGraph(segments, speed, 0, fps, false, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(directory, fmt.Sprintf("fps%d.txt", fps))
		if err := os.WriteFile(path, []byte(graph), 0600); err != nil {
			t.Fatal(err)
		}
		var streams [2][]packet
		for index := range streams {
			args := []string{"-v", "error", "-i", source, "-/filter_complex", path, "-map", "[outv]", "-an", "-fps_mode", "vfr", "-enc_time_base", "1:1000000", "-c:v", "libx264", "-preset", "veryfast", "-crf", "22", "-pix_fmt", "yuv420p"}
			if index == 1 {
				args = append(args, "-bsf:v", exportPacketDurationFilter(duration))
			}
			args = append(args, "-f", "framecrc", "-")
			data := zoomExportMediaCommand(t, ff, args...)
			if err := os.WriteFile(filepath.Join(directory, fmt.Sprintf("fps%d-bsf%d.framecrc.txt", fps, index)), data, 0600); err != nil {
				t.Fatal(err)
			}
			streams[index] = parse(data)
		}
		if len(streams[0]) == 0 || len(streams[0]) != len(streams[1]) {
			t.Fatal("BSF altered pre-mux packet count")
		}
		for i, after := range streams[1] {
			before := streams[0][i]
			remaining := int64(math.Ceil(duration*1000000)) - before.PTS
			if remaining < 1 {
				t.Fatal("presentation PTS is already outside logical end")
			}
			wantDuration := before.Duration
			if remaining < wantDuration {
				wantDuration = remaining
			}
			if before.PTS != after.PTS || before.DTS != after.DTS || before.CRC != after.CRC || after.Duration != wantDuration {
				t.Fatalf("BSF changed more than the precise remaining duration: before=%+v after=%+v want=%d", before, after, wantDuration)
			}
		}
	}
}

func TestZoomExportAudioTailEnvelope(t *testing.T) {
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	if ff == "" || probe == "" {
		t.Fatal("offline FFmpeg and ffprobe are required")
	}
	directory := zoomExportMediaDirectory(t)
	type result struct {
		Rate             int     `json:"sampleRate"`
		Tail             float64 `json:"sourceTailSeconds"`
		Speed            float64 `json:"speed"`
		Duration         float64 `json:"logicalDuration"`
		DecodedSamples   int     `json:"decodedSamples"`
		LogicalSamples   int     `json:"logicalSamples"`
		PulseFirst       float64 `json:"pulseFirst"`
		PulseLast        float64 `json:"pulseLast"`
		PulseSpan        float64 `json:"pulseSpan"`
		StrongSamples    int     `json:"strongSamples"`
		StrongEnergy     float64 `json:"strongEnergy"`
		PeakRMS          float64 `json:"peakRMS"`
		EOF10msRMS       float64 `json:"eof10msRMS"`
		OnsetError       float64 `json:"onsetError"`
		AudioDeclaredEnd float64 `json:"audioDeclaredEnd"`
	}
	var results []result
	defer func() { zoomExportMediaEvidence(t, filepath.Join(directory, "audio-tail-envelope.json"), results) }()
	segments := []Segment{{.1, .5}, {.7, 1.3}}
	for _, rate := range []int{48000, 44100} {
		for _, tail := range []float64{.02, .04} {
			source := filepath.Join(directory, fmt.Sprintf("source-%d-tail%g.mp4", rate, tail))
			audio := fmt.Sprintf("aevalsrc=exprs='0.005*sin(2*PI*440*t)+if(gte(t,%.17g),0.7*sin(2*PI*1000*t),0)':s=%d:d=1.3", 1.3-tail, rate)
			video := "color=c=black:s=320x180:r=60:d=1.3,drawbox=x=0:y=0:w=iw:h=ih:c=white:t=fill:enable='gte(t,1.25)'"
			zoomExportMediaCommand(t, ff, "-v", "error", "-y", "-f", "lavfi", "-i", video, "-f", "lavfi", "-i", audio, "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-b:a", "192k", source)
			for _, speed := range []float64{.5, .75, 1, 1.25, 1.5, 2} {
				output := filepath.Join(directory, fmt.Sprintf("rate%d-tail%g-speed%g.mp4", rate, tail, speed))
				if err := runExportWithZoom(ff, source, output, segments, speed, 0, 0, true, nil, nil); err != nil {
					t.Fatal(err)
				}
				duration, _ := exportLogicalDuration(segments, speed)
				data := zoomExportMediaCommand(t, ff, "-v", "error", "-i", output, "-vn", "-ac", "1", "-ar", strconv.Itoa(rate), "-f", "s16le", "-")
				logicalSamples := int(math.Round(duration * float64(rate)))
				row := result{Rate: rate, Tail: tail, Speed: speed, Duration: duration, DecodedSamples: len(data) / 2, LogicalSamples: logicalSamples, PulseFirst: -1}
				if row.DecodedSamples < logicalSamples-1 {
					t.Fatal("AAC decoded audio ended before its logical sample interval")
				}
				limitSamples := logicalSamples
				if row.DecodedSamples < limitSamples {
					limitSamples = row.DecodedSamples
				}
				block := rate / 1000
				start := int(math.Max(0, duration-.12-2*tail/speed) * float64(rate))
				for first := start; first+block <= limitSamples; first += block {
					energy := 0.0
					for i := first; i < first+block; i++ {
						sample := float64(int16(binary.LittleEndian.Uint16(data[i*2:])))
						energy += sample * sample
					}
					rms := math.Sqrt(energy / float64(block))
					row.PeakRMS = math.Max(row.PeakRMS, rms)
					if rms > 3000 {
						if row.PulseFirst < 0 {
							row.PulseFirst = float64(first) / float64(rate)
						}
						row.PulseLast = float64(first+block) / float64(rate)
						row.StrongSamples += block
						row.StrongEnergy += energy
					}
				}
				row.PulseSpan = row.PulseLast - row.PulseFirst
				row.OnsetError = row.PulseFirst - (duration - tail/speed)
				energy, count := 0.0, 0
				for i := int((duration - .01) * float64(rate)); i < limitSamples; i++ {
					sample := float64(int16(binary.LittleEndian.Uint16(data[i*2:])))
					energy += sample * sample
					count++
				}
				row.EOF10msRMS = math.Sqrt(energy / float64(count))
				infoData := zoomExportMediaCommand(t, probe, "-v", "error", "-select_streams", "a:0", "-show_entries", "stream=start_time,duration,sample_rate", "-of", "json", output)
				var metadata struct {
					Streams []struct {
						Start    string `json:"start_time"`
						Duration string `json:"duration"`
						Rate     string `json:"sample_rate"`
					} `json:"streams"`
				}
				if err := json.Unmarshal(infoData, &metadata); err != nil || len(metadata.Streams) != 1 {
					t.Fatal("AAC declared interval missing")
				}
				if metadata.Streams[0].Rate != strconv.Itoa(rate) {
					t.Fatal("AAC sample rate unexpectedly changed")
				}
				begin, _ := strconv.ParseFloat(metadata.Streams[0].Start, 64)
				declared, _ := strconv.ParseFloat(metadata.Streams[0].Duration, 64)
				row.AudioDeclaredEnd = begin + declared
				results = append(results, row)
				t.Logf("rate=%d tail=%g speed=%g pulse=%.6f..%.6f span=%.6f onsetError=%.6f EOF10RMS=%.1f", rate, tail, speed, row.PulseFirst, row.PulseLast, row.PulseSpan, row.OnsetError, row.EOF10msRMS)
				// WSOLA can shift or spread a short tone. Judge the complete
				// identifiable envelope and its timing, never the last 10ms alone.
				if row.PulseFirst < 0 || row.StrongSamples == 0 || row.StrongEnergy <= 0 || math.Abs(row.OnsetError) > 1.0/(60*speed)+1024.0/float64(rate) || math.Abs(row.AudioDeclaredEnd-duration) > 1.0/float64(rate)+1e-9 {
					t.Fatal("tail pulse envelope or declared audio interval was not preserved")
				}
				pixels := zoomExportMediaCommand(t, ff, "-v", "error", "-i", output, "-an", "-fps_mode", "passthrough", "-f", "rawvideo", "-pix_fmt", "gray", "-threads", "1", "-")
				if len(pixels) < 320*180 || pixels[len(pixels)-320*180/2] < 200 {
					t.Fatal("last identifiable video marker was lost")
				}
			}
		}
	}
}

func zoomExportFlashTimes(t *testing.T, ff, probe, video string, width, height int) ([]float64, []float64) {
	t.Helper()
	times := zoomExportFrameTimes(t, probe, video)
	data := zoomExportMediaCommand(t, ff, "-v", "error", "-i", video, "-an", "-fps_mode", "passthrough", "-f", "rawvideo", "-pix_fmt", "gray", "-threads", "1", "-")
	frameBytes := width * height
	if len(data) != len(times)*frameBytes {
		t.Fatalf("decoded video length %d does not match %d frames", len(data), len(times))
	}
	var flashes []float64
	wasWhite := false
	for i, seconds := range times {
		frame := data[i*frameBytes : (i+1)*frameBytes]
		white := frame[len(frame)/2] > 200
		if white && !wasWhite {
			flashes = append(flashes, seconds)
		}
		wasWhite = white
	}
	return flashes, times
}

func zoomExportAudioPulseTimes(t *testing.T, ff, video string) ([]float64, float64) {
	t.Helper()
	data := zoomExportMediaCommand(t, ff, "-v", "error", "-i", video, "-vn", "-ac", "1", "-ar", "48000", "-f", "s16le", "-")
	const block = 96 // 2ms energy windows, independent of AAC packet boundaries.
	var pulses []float64
	lastLoud := -1.0
	for first := 0; first+block <= len(data)/2; first += block {
		var energy float64
		for i := first; i < first+block; i++ {
			value := float64(int16(binary.LittleEndian.Uint16(data[i*2:])))
			energy += value * value
		}
		if math.Sqrt(energy/block) > 3000 {
			seconds := float64(first) / 48000
			if lastLoud < 0 || seconds-lastLoud > .08 {
				pulses = append(pulses, seconds)
			}
			lastLoud = seconds
		}
	}
	return pulses, float64(len(data)/2) / 48000
}

func TestZoomExportAudioVideoCutMapping(t *testing.T) {
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	if ff == "" || probe == "" {
		t.Fatal("offline FFmpeg and ffprobe are required")
	}
	directory := zoomExportMediaDirectory(t)
	source := filepath.Join(directory, "flash-pulse-source.mp4")
	var pulseExpressions []string
	for i := 0; i < 6; i++ {
		pulseExpressions = append(pulseExpressions, fmt.Sprintf("between(t,%.1f,%.1f)", float64(i)+.8, float64(i)+.9))
	}
	pulseExpression := strings.Join(pulseExpressions, "+")
	videoFilter := "color=c=black:s=320x180:r=30:d=6.5,drawbox=x=0:y=0:w=iw:h=ih:c=white:t=fill:enable='" + pulseExpression + "'"
	audioFilter := "aevalsrc=exprs='if(" + pulseExpression + ",0.8*sin(2*PI*1000*t),0)':s=48000:d=6.5"
	zoomExportMediaCommand(t, ff, "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", videoFilter,
		"-f", "lavfi", "-i", audioFilter, "-c:v", "libx264", "-preset", "veryfast", "-crf", "22", "-pix_fmt", "yuv420p", "-c:a", "aac", "-b:a", "192k", source)
	sourceFlash, _ := zoomExportFlashTimes(t, ff, probe, source, 320, 180)
	sourcePulse, _ := zoomExportAudioPulseTimes(t, ff, source)
	if len(sourceFlash) != 6 || len(sourcePulse) != 6 {
		t.Fatalf("source signals missing: video=%v audio=%v", sourceFlash, sourcePulse)
	}
	program, err := CompileZoom([]ZoomEvent{{Kind: "down", Time: .1, X: .7, Y: .3}, {Kind: "up", Time: 6.2}}, 320, 180, 6.5)
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		Name         string    `json:"name"`
		Zoom         bool      `json:"zoom"`
		Speed        float64   `json:"speed"`
		Segments     []Segment `json:"segments"`
		VideoOnsets  []float64 `json:"videoOnsets"`
		AudioOnsets  []float64 `json:"audioOnsets"`
		VideoDelta   []float64 `json:"videoDeltaFromSourceMap"`
		AudioDelta   []float64 `json:"audioDeltaFromSourceMap"`
		AVDelta      []float64 `json:"videoMinusAudio"`
		AVDrift      float64   `json:"firstToLastAVDrift"`
		VideoEnd     float64   `json:"videoEnd"`
		AudioEnd     float64   `json:"audioEnd"`
		EndDelta     float64   `json:"videoMinusAudioEnd"`
		FrameSeconds float64   `json:"outputFrameSeconds"`
		Passed       bool      `json:"passed"`
	}
	mapSource := func(seconds float64, segments []Segment, speed float64) float64 {
		offset := 0.0
		for _, segment := range segments {
			if seconds >= segment.Start && seconds < segment.End {
				return (offset + seconds - segment.Start) / speed
			}
			offset += segment.End - segment.Start
		}
		return math.NaN()
	}
	var results []result
	defer func() {
		zoomExportMediaEvidence(t, filepath.Join(directory, "audio-video-cut-mapping.json"), struct {
			SourceFlash []float64 `json:"sourceFlash"`
			SourcePulse []float64 `json:"sourcePulse"`
			Results     []result  `json:"results"`
		}{sourceFlash, sourcePulse, results})
	}()
	failures := 0
	for _, aligned := range []bool{true, false} {
		var segments []Segment
		name := "aligned"
		for i := 0; i < 6; i++ {
			start, end := float64(i)+.5, float64(i)+1.1
			if !aligned {
				name = "nonaligned"
				start, end = float64(i)+.537, float64(i)+1.113
			}
			segments = append(segments, Segment{start, end})
		}
		for _, speed := range []float64{.5, .75, 1, 1.25, 1.5, 2} {
			for _, enableZoom := range []bool{true, false} {
				row := result{Name: name, Speed: speed, Segments: segments, Passed: true}
				row.Zoom = enableZoom
				var model *ZoomProgram
				if enableZoom {
					model = &program
				}
				output := filepath.Join(directory, fmt.Sprintf("%s-speed-%g-zoom-%v.mp4", name, speed, enableZoom))
				if err := runExportWithZoom(ff, source, output, segments, speed, 0, 0, true, nil, model); err != nil {
					t.Fatal(err)
				}
				var times []float64
				row.VideoOnsets, times = zoomExportFlashTimes(t, ff, probe, output, 320, 180)
				row.AudioOnsets, row.AudioEnd = zoomExportAudioPulseTimes(t, ff, output)
				if len(row.VideoOnsets) != 6 || len(row.AudioOnsets) != 6 || len(times) < 2 {
					t.Fatalf("signals lost at %s speed=%g: video=%v audio=%v", name, speed, row.VideoOnsets, row.AudioOnsets)
				}
				var steps []float64
				for i := 1; i < len(times); i++ {
					steps = append(steps, times[i]-times[i-1])
				}
				sort.Float64s(steps)
				row.FrameSeconds = steps[len(steps)/2]
				row.VideoEnd = times[len(times)-1] + row.FrameSeconds
				row.EndDelta = row.VideoEnd - row.AudioEnd
				for i := range row.VideoOnsets {
					row.VideoDelta = append(row.VideoDelta, row.VideoOnsets[i]-mapSource(sourceFlash[i], segments, speed))
					row.AudioDelta = append(row.AudioDelta, row.AudioOnsets[i]-mapSource(sourcePulse[i], segments, speed))
					row.AVDelta = append(row.AVDelta, row.VideoOnsets[i]-row.AudioOnsets[i])
				}
				row.AVDrift = row.AVDelta[len(row.AVDelta)-1] - row.AVDelta[0]
				// One output video frame plus one AAC packet is a measurable codec
				// sampling bound; cumulative multi-cut drift must not exceed it.
				limit := row.FrameSeconds + 1024.0/48000
				if math.Abs(row.AVDrift) > limit || math.Abs(row.EndDelta) > limit {
					row.Passed = false
					failures++
				}
				results = append(results, row)
				t.Logf("%s speed=%g zoom=%v AV=%v drift=%.6f end=%.6f limit=%.6f", name, speed, enableZoom, row.AVDelta, row.AVDrift, row.EndDelta, limit)
			}
		}
	}
	if failures > 0 {
		t.Fatalf("audio/video mapping blocked in %d cases; see saved evidence", failures)
	}
}

// Historical regression evidence for the discarded per-segment atempo chain.
// This diagnostic measures that chain; it does not assert production behavior.
func TestZoomExportAudioVideoSegmentDiagnostics(t *testing.T) {
	ff := findProgram("ffmpeg")
	if ff == "" {
		t.Fatal("offline FFmpeg is required")
	}
	directory := zoomExportMediaDirectory(t)
	source := os.Getenv("CLIPREC_STAGE5_DIAGNOSTIC_SOURCE")
	if source == "" {
		source = filepath.Join(directory, "diagnostic-source.mp4")
		zoomExportMediaCommand(t, ff, "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "color=c=black:s=320x180:r=30:d=6.5",
			"-f", "lavfi", "-i", "anullsrc=r=48000:cl=mono:d=6.5", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", source)
	}
	type stream struct {
		Count   int     `json:"frames"`
		Samples int     `json:"samples"`
		First   float64 `json:"firstPTS"`
		Last    float64 `json:"lastPTS"`
		End     float64 `json:"endPTS"`
	}
	type row struct {
		Segment     Segment `json:"segment"`
		Speed       float64 `json:"speed"`
		VideoBefore stream  `json:"videoBefore"`
		VideoAfter  stream  `json:"videoAfter"`
		AudioBefore stream  `json:"audioBefore"`
		AudioAfter  stream  `json:"audioAfter"`
		PCMSamples  int     `json:"pcmSamples"`
	}
	parse := func(log, marker string, audio bool) stream {
		result := stream{}
		for _, line := range strings.Split(log, "\n") {
			if !strings.Contains(line, marker) || !strings.Contains(line, "pts_time:") {
				continue
			}
			var seconds, duration float64
			var samples int
			for _, field := range strings.Fields(line) {
				if strings.HasPrefix(field, "pts_time:") {
					seconds, _ = strconv.ParseFloat(strings.TrimPrefix(field, "pts_time:"), 64)
				}
				if strings.HasPrefix(field, "duration_time:") {
					duration, _ = strconv.ParseFloat(strings.TrimPrefix(field, "duration_time:"), 64)
				}
				if strings.HasPrefix(field, "nb_samples:") {
					samples, _ = strconv.Atoi(strings.TrimPrefix(field, "nb_samples:"))
				}
			}
			if result.Count == 0 {
				result.First = seconds
			}
			result.Count++
			result.Samples += samples
			result.Last = seconds
			if audio {
				duration = float64(samples) / 48000
			}
			result.End = seconds + duration
		}
		return result
	}
	var rows []row
	for _, segment := range []Segment{{.5, 1.1}, {.537, 1.113}, {2.047, 2.613}} {
		for _, speed := range []float64{.5, 1, 1.5, 2} {
			item := row{Segment: segment, Speed: speed}
			video := fmt.Sprintf("trim=start=%.6f:end=%.6f,showinfo@before,settb=AVTB,setpts=(PTS-STARTPTS)/%.6f,showinfo@after", segment.Start, segment.End, speed)
			audio := fmt.Sprintf("aresample=async=1:first_pts=0,apad,atrim=start=%.6f:end=%.6f,asetpts=PTS-STARTPTS,ashowinfo@before,atempo=%.6f,ashowinfo@after", segment.Start, segment.End, speed)
			for _, isAudio := range []bool{false, true} {
				args := []string{"-hide_banner", "-loglevel", "info", "-i", source}
				if isAudio {
					args = append(args, "-vn", "-af", audio, "-ac", "1", "-ar", "48000", "-f", "s16le", "-")
				} else {
					args = append(args, "-an", "-vf", video, "-fps_mode", "passthrough", "-f", "null", "-")
				}
				cmd := exec.Command(ff, args...)
				hideCommandWindow(cmd)
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				data, err := cmd.Output()
				if err != nil {
					t.Fatalf("segment diagnostic: %v %s", err, stderr.String())
				}
				kind := "video"
				if isAudio {
					kind = "audio"
					item.AudioBefore = parse(stderr.String(), "ashowinfo@before", true)
					item.AudioAfter = parse(stderr.String(), "ashowinfo@after", true)
					item.PCMSamples = len(data) / 2
				} else {
					item.VideoBefore = parse(stderr.String(), "showinfo@before", false)
					item.VideoAfter = parse(stderr.String(), "showinfo@after", false)
				}
				path := filepath.Join(directory, fmt.Sprintf("segment-%.3f-%.3f-speed-%g-%s.log", segment.Start, segment.End, speed, kind))
				if err := os.WriteFile(path, stderr.Bytes(), 0600); err != nil {
					t.Fatal(err)
				}
			}
			rows = append(rows, item)
			t.Logf("segment %.3f..%.3f speed=%g video first/end=%g/%g audio samples %d→%d PCM=%d", segment.Start, segment.End, speed, item.VideoBefore.First, item.VideoAfter.End, item.AudioBefore.Samples, item.AudioAfter.Samples, item.PCMSamples)
		}
	}
	zoomExportMediaEvidence(t, filepath.Join(directory, "segment-stream-timestamps.json"), rows)
}
