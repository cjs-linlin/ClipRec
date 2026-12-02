package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// The controller may ignore a segment stopped before its first video frame.
var errRecordingPartEmpty = errors.New("recording part has no video frames")

const recordingJoinBatchSize = 8

type recordingJoinPart struct {
	video         string
	source        ZoomSource // Complete identity used by the segment's finalized sidecar.
	duration      float64    // Video stream duration, never the audio/container tail.
	audio         bool
	copySignature string // Nonempty only for zero-origin, independently decodable H.264.
	copyTimeScale int
}

func recordingPartDuration(probe, video string) (float64, error) {
	p, err := probeRecordingJoinPart(context.Background(), probe, video)
	return p.duration, err
}

func probeRecordingJoinPart(ctx context.Context, probe, video string) (recordingJoinPart, error) {
	p := recordingJoinPart{video: video}
	st, err := os.Stat(video)
	if err != nil {
		return p, err
	}
	if st.IsDir() || st.Size() == 0 {
		return p, errRecordingPartEmpty
	}
	cmd := exec.CommandContext(ctx, probe, "-v", "error", "-select_streams", "v:0", "-read_intervals", "%+#1", "-show_frames", "-show_data_hash", "sha256", "-show_entries", "stream=width,height,duration,duration_ts,time_base,codec_name,profile,level,has_b_frames,pix_fmt,extradata_hash:format=duration:frame=best_effort_timestamp_time,key_frame", "-of", "json", video)
	hideCommandWindow(cmd)
	data, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return p, ctx.Err()
		}
		return p, fmt.Errorf("无法读取录制片段：%w", err)
	}
	var result struct {
		Streams []struct {
			Width, Height int
			Duration      string      `json:"duration"`
			DurationTS    json.Number `json:"duration_ts"`
			TimeBase      string      `json:"time_base"`
			Codec         string      `json:"codec_name"`
			Profile       string      `json:"profile"`
			Level         int         `json:"level"`
			BFrames       int         `json:"has_b_frames"`
			PixelFormat   string      `json:"pix_fmt"`
			ExtraHash     string      `json:"extradata_hash"`
		} `json:"streams"`
		Frames []struct {
			Time string `json:"best_effort_timestamp_time"`
			Key  int    `json:"key_frame"`
		} `json:"frames"`
		Format struct{ Duration string } `json:"format"`
	}
	if err = json.Unmarshal(data, &result); err != nil {
		return p, err
	}
	if len(result.Streams) == 0 || len(result.Frames) == 0 {
		return p, errRecordingPartEmpty
	}
	s := result.Streams[0]
	p.duration, err = recordingVideoDuration(s.DurationTS.String(), s.TimeBase, s.Duration)
	if err != nil {
		return p, err
	}
	first, err := strconv.ParseFloat(result.Frames[0].Time, 64)
	if err != nil || !finiteZoom(first) || s.Width < 2 || s.Height < 2 {
		return p, errors.New("录制片段首帧或尺寸无效")
	}
	containerDuration, err := strconv.ParseFloat(result.Format.Duration, 64)
	if err != nil || !finiteZoom(containerDuration) || containerDuration <= 0 {
		return p, errors.New("录制片段容器时长无效")
	}
	p.source = ZoomSource{Name: filepath.Base(video), Bytes: st.Size(), ModTimeNanos: st.ModTime().UnixNano(), Width: s.Width, Height: s.Height, Duration: containerDuration, FirstPTS: first}
	numerator, denominator, _ := strings.Cut(s.TimeBase, "/")
	timeScale, _ := strconv.Atoi(denominator)
	// A lossless intermediate can be High 4:4:4 Predictive even with yuv420p.
	// Never let matching intermediate SPS/PPS bypass the WMF output contract.
	compatibleProfile := s.Profile == "Main" || s.Profile == "Baseline" || s.Profile == "Constrained Baseline"
	if compatibleProfile && s.Codec == "h264" && s.PixelFormat == "yuv420p" && s.BFrames == 0 && s.ExtraHash != "" && result.Frames[0].Key == 1 && math.Abs(first) <= DefaultZoomSpec().Epsilon && numerator == "1" && timeScale > 0 {
		p.copySignature = fmt.Sprintf("%s/%s/%d/%s/%s/%s", s.Codec, s.Profile, s.Level, s.PixelFormat, s.TimeBase, s.ExtraHash)
		p.copyTimeScale = timeScale
	}
	cmd = exec.CommandContext(ctx, probe, "-v", "error", "-select_streams", "a:0", "-show_entries", "stream=index", "-of", "csv=p=0", video)
	hideCommandWindow(cmd)
	data, err = cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return p, ctx.Err()
		}
		return p, fmt.Errorf("无法读取片段音轨：%w", err)
	}
	p.audio = strings.TrimSpace(string(data)) != ""
	return p, nil
}

func recordingVideoDuration(ticks, timeBase, fallback string) (float64, error) {
	duration := 0.0
	if n, err := strconv.ParseInt(ticks, 10, 64); err == nil {
		num, den, ok := strings.Cut(timeBase, "/")
		a, e1 := strconv.ParseInt(num, 10, 64)
		b, e2 := strconv.ParseInt(den, 10, 64)
		if ok && e1 == nil && e2 == nil && a > 0 && b > 0 {
			duration = float64(n) * float64(a) / float64(b)
		}
	}
	if duration == 0 {
		duration, _ = strconv.ParseFloat(fallback, 64)
	}
	if !finiteZoom(duration) || duration <= 0 {
		return 0, errRecordingPartEmpty
	}
	return duration, nil
}

func joinRecordingParts(ff, probe string, parts []string, output string) error {
	return joinRecordingPartsContext(context.Background(), ff, probe, parts, output)
}

// Inputs remain owned by the controller until both the video and rebound
// sidecar are durable. In particular, cancellation never removes an input.
func joinRecordingPartsContext(ctx context.Context, ff, probe string, parts []string, output string) error {
	return joinRecordingPartsOwned(ctx, ff, probe, parts, output, false)
}

// The controller reserves both paths with O_EXCL before recording starts.
// Only this explicit entry accepts those two still-empty owned placeholders.
func joinReservedRecordingPartsContext(ctx context.Context, ff, probe string, parts []string, output string) error {
	return joinRecordingPartsOwned(ctx, ff, probe, parts, output, true)
}

// Only the live session supplies this metadata after joining the encoder and
// sidecar writer. Stat validation prevents stale entries from hiding changes.
// A single owned part is adopted by a same-directory rename, with no media pass.
func joinReservedRecordingPartsCachedContext(ctx context.Context, ff, probe string, parts []recordingJoinPart, output string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(parts) == 0 {
		return errRecordingPartEmpty
	}
	destination, err := filepath.Abs(output)
	if err != nil {
		return err
	}
	inputs := append([]recordingJoinPart(nil), parts...)
	seen := make(map[string]bool)
	for i := range inputs {
		p := &inputs[i]
		path, err := filepath.Abs(p.video)
		if err != nil {
			return err
		}
		key := strings.ToLower(filepath.Clean(path))
		if strings.EqualFold(path, destination) || !strings.EqualFold(filepath.Dir(path), filepath.Dir(destination)) || seen[key] {
			return errors.New("录制片段必须是同一会话目录内互不重复的独立文件")
		}
		seen[key], p.video = true, path
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() || !completeZoomSource(p.source) || st.Size() != p.source.Bytes || st.ModTime().UnixNano() != p.source.ModTimeNanos || !strings.EqualFold(filepath.Base(path), p.source.Name) || !finiteZoom(p.duration) || p.duration <= 0 {
			return fmt.Errorf("录制片段元数据已失效：%s", filepath.Base(path))
		}
		if i > 0 && (p.source.Width != inputs[0].source.Width || p.source.Height != inputs[0].source.Height) {
			return errors.New("录制片段尺寸不一致")
		}
	}
	reservations, err := reserveRecordingJoinOutput(destination, true)
	if err != nil {
		return err
	}
	return joinPreparedRecordingParts(ctx, ff, probe, inputs, destination, reservations, true, recordingJoinBatchSize)
}

func joinRecordingPartsOwned(ctx context.Context, ff, probe string, parts []string, output string, reserved bool) error {
	return joinRecordingPartsOwnedBatch(ctx, ff, probe, parts, output, reserved, recordingJoinBatchSize)
}

func joinRecordingPartsOwnedBatch(ctx context.Context, ff, probe string, parts []string, output string, reserved bool, batchSize int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(parts) == 0 {
		return errRecordingPartEmpty
	}
	if batchSize < 2 {
		return errors.New("录制合成批次必须至少容纳两个片段")
	}
	destination, err := filepath.Abs(output)
	if err != nil {
		return err
	}
	reservations, err := reserveRecordingJoinOutput(destination, reserved)
	if err != nil {
		return err
	}
	if !reserved {
		defer func() {
			for path, expected := range reservations {
				if recordingJoinReservationMatches(path, expected) == nil {
					_ = os.Remove(path) // Only our own unchanged empty placeholder.
				}
			}
		}()
	}
	inputs := make([]recordingJoinPart, 0, len(parts))
	seen := make(map[string]bool)
	for _, video := range parts {
		path, err := filepath.Abs(video)
		if err != nil {
			return err
		}
		key := strings.ToLower(filepath.Clean(path))
		if strings.EqualFold(path, destination) || !strings.EqualFold(filepath.Dir(path), filepath.Dir(destination)) || seen[key] {
			return errors.New("录制片段必须是同一会话目录内互不重复的独立文件")
		}
		seen[key] = true
		p, err := probeRecordingJoinPart(ctx, probe, path)
		if err != nil {
			return fmt.Errorf("片段 %s：%w", filepath.Base(path), err)
		}
		if len(inputs) > 0 && (p.source.Width != inputs[0].source.Width || p.source.Height != inputs[0].source.Height) {
			return errors.New("录制片段尺寸不一致")
		}
		inputs = append(inputs, p)
	}
	return joinPreparedRecordingParts(ctx, ff, probe, inputs, destination, reservations, false, batchSize)
}

func joinPreparedRecordingParts(ctx context.Context, ff, probe string, inputs []recordingJoinPart, destination string, reservations map[string]os.FileInfo, adoptSingle bool, batchSize int) error {
	if len(inputs) == 1 && adoptSingle {
		final := inputs[0].source
		final.Name = filepath.Base(destination)
		doc := recordingJoinedSidecar(inputs, final)
		for path, expected := range reservations {
			if err := recordingJoinReservationMatches(path, expected); err != nil {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := os.Rename(inputs[0].video, destination); err != nil {
			return err
		}
		// Destination stays registered with the session, including cancellation
		// between rename and sidecar replacement.
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := recordingJoinReservationMatches(ZoomSidecarPath(destination), reservations[ZoomSidecarPath(destination)]); err != nil {
			return err
		}
		return errors.Join(WriteZoomSidecar(destination, doc), ctx.Err())
	}
	prepared, cleanup, err := prepareRecordingJoinBatches(ctx, ff, probe, inputs, filepath.Dir(destination), batchSize)
	defer cleanup()
	if err != nil {
		return err
	}
	stage, err := newRecordingJoinStage(filepath.Dir(destination), ".cliprec-join-*.mp4")
	if err != nil {
		return err
	}
	defer os.Remove(stage)
	if len(inputs) == 1 {
		err = copyRecordingPart(ctx, inputs[0].video, stage)
	} else {
		err = encodeRecordingJoin(ctx, ff, prepared, stage)
	}
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	final, err := probeRecordingJoinPart(ctx, probe, stage)
	if err != nil {
		return err
	}
	final.source.Name = filepath.Base(destination)
	doc := recordingJoinedSidecar(inputs, final.source)
	for path, expected := range reservations {
		if err = recordingJoinReservationMatches(path, expected); err != nil {
			return err
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = os.Rename(stage, destination); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = recordingJoinReservationMatches(ZoomSidecarPath(destination), reservations[ZoomSidecarPath(destination)]); err != nil {
		return err
	}
	if err = WriteZoomSidecar(destination, doc); err != nil {
		return fmt.Errorf("视频已保留，合并放大事件失败：%w", err)
	}
	return ctx.Err()
}

func newRecordingJoinStage(directory, pattern string) (string, error) {
	file, err := os.CreateTemp(directory, pattern)
	if err != nil {
		return "", err
	}
	path := file.Name()
	closeErr := file.Close()
	err = errors.Join(closeErr, os.Remove(path))
	if err != nil {
		return "", err
	}
	return path, nil
}

// Only a bounded number of decoders and command-line arguments are alive at
// once. Intermediate MOVs retain lossless source pixels and float32 audio;
// only the final pass performs lossy video/AAC encoding. Keep the original D
// sums rather than repeatedly rounding the intermediate container duration.
func prepareRecordingJoinBatches(ctx context.Context, ff, probe string, parts []recordingJoinPart, directory string, batchSize int) ([]recordingJoinPart, func(), error) {
	var temporary []string
	cleanup := func() {
		for _, path := range temporary {
			_ = os.Remove(path)
		}
	}
	for len(parts) > batchSize {
		next := make([]recordingJoinPart, 0, (len(parts)+batchSize-1)/batchSize)
		for start := 0; start < len(parts); start += batchSize {
			if err := ctx.Err(); err != nil {
				return nil, cleanup, err
			}
			group := parts[start:min(start+batchSize, len(parts))]
			if len(group) == 1 {
				next = append(next, group[0])
				continue
			}
			stage, err := newRecordingJoinStage(directory, ".cliprec-batch-*.mov")
			if err != nil {
				return nil, cleanup, err
			}
			temporary = append(temporary, stage, ZoomSidecarPath(stage))
			if err = encodeRecordingJoinMode(ctx, ff, group, stage, true); err != nil {
				return nil, cleanup, err
			}
			joined, err := probeRecordingJoinPart(ctx, probe, stage)
			if err != nil {
				return nil, cleanup, err
			}
			joined.duration = 0
			for _, p := range group {
				joined.duration += p.duration
			}
			doc := recordingJoinedSidecar(group, joined.source)
			if err = ctx.Err(); err != nil {
				return nil, cleanup, err
			}
			if err = WriteZoomSidecar(stage, doc); err != nil {
				return nil, cleanup, err
			}
			next = append(next, joined)
		}
		parts = next
	}
	return parts, cleanup, nil
}

func reserveRecordingJoinOutput(output string, owned bool) (map[string]os.FileInfo, error) {
	paths := []string{output, ZoomSidecarPath(output)}
	infos := make(map[string]os.FileInfo, len(paths))
	for _, path := range paths {
		if !owned {
			file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				for created, expected := range infos {
					if recordingJoinReservationMatches(created, expected) == nil {
						_ = os.Remove(created)
					}
				}
				return nil, fmt.Errorf("合成目标不能覆盖现有文件：%w", err)
			}
			info, statErr := file.Stat()
			err = errors.Join(statErr, file.Close())
			if err != nil {
				return nil, err
			}
			infos[path] = info
		} else {
			info, err := os.Lstat(path)
			if err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
				return nil, fmt.Errorf("录制合成目标必须为本会话的空文件占位：%s", filepath.Base(path))
			}
			infos[path] = info
		}
	}
	return infos, nil
}

func recordingJoinReservationMatches(path string, expected os.FileInfo) error {
	actual, err := os.Lstat(path)
	if err != nil || expected == nil || !actual.Mode().IsRegular() || actual.Size() != 0 || !os.SameFile(expected, actual) {
		return fmt.Errorf("本会话的合成占位文件已改变：%s", filepath.Base(path))
	}
	return nil
}

func copyRecordingPart(ctx context.Context, source, output string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	buf := make([]byte, 256*1024)
	for {
		if err = ctx.Err(); err != nil {
			break
		}
		n, readErr := in.Read(buf)
		if n > 0 {
			if _, err = out.Write(buf[:n]); err != nil {
				break
			}
		}
		if readErr != nil {
			if readErr != io.EOF {
				err = readErr
			}
			break
		}
	}
	if err == nil {
		err = out.Sync()
	}
	return errors.Join(err, out.Close())
}

func recordingJoinGraph(parts []recordingJoinPart) (string, bool, float64) {
	audio := false
	for _, p := range parts {
		audio = audio || p.audio
	}
	var filters, pairs []string
	offset := 0.0
	for i, p := range parts {
		v, a := fmt.Sprintf("v%d", i), fmt.Sprintf("a%d", i)
		filters = append(filters, fmt.Sprintf("[%d:v:0]settb=AVTB,setpts=PTS-(%s)/TB,trim=start=0:end=%s,setsar=1[%s]", i, zoomExportNumber(p.source.FirstPTS), zoomExportNumber(p.duration), v))
		{
			// Round global boundaries rather than each segment length; rounding
			// therefore stays below half a sample across any number of pauses.
			samples := int64(math.Round((offset+p.duration)*48000)) - int64(math.Round(offset*48000))
			var input string
			if p.audio {
				input = fmt.Sprintf("[%d:a:0]asetpts=PTS-(%s)/TB,aresample=48000:async=1:first_pts=0,aformat=sample_fmts=fltp:channel_layouts=stereo,apad", i, zoomExportNumber(p.source.FirstPTS))
			} else {
				input = "anullsrc=r=48000:cl=stereo"
			}
			// concat estimates video EOF from mean frame spacing; an internal
			// audio clock also supplies D for a single-frame video-only segment.
			// Correct its sub-sample rounding at the endpoint instead of letting
			// the rounding grow at every concat boundary.
			correction := p.duration - float64(samples)/48000
			filters = append(filters, fmt.Sprintf("%s,atrim=end_sample=%d,asettb=1/1000000,asetpts=PTS-STARTPTS+(%s)/TB[%s]", input, samples, zoomExportNumber(correction), a))
			pairs = append(pairs, "["+v+"]["+a+"]")
		}
		offset += p.duration
	}
	filters = append(filters, fmt.Sprintf("%sconcat=n=%d:v=1:a=1[outv][joined-a]", strings.Join(pairs, ""), len(parts)))
	if audio {
		filters = append(filters, "[joined-a]anull[outa]")
	} else {
		filters = append(filters, "[joined-a]anullsink")
	}
	return strings.Join(filters, ";"), audio, offset
}

func encodeRecordingJoin(ctx context.Context, ff string, parts []recordingJoinPart, output string) error {
	if recordingJoinCanCopyVideo(parts) {
		if _, err := os.Lstat(output); !os.IsNotExist(err) {
			return fmt.Errorf("合成暂存路径不能覆盖已有文件：%s", output)
		}
		if err := copyRecordingJoinVideo(ctx, ff, parts, output); err == nil {
			return nil
		} else if ctx.Err() != nil {
			return ctx.Err()
		} else {
			log.Printf("recording video-copy join unavailable, using compatible encode: %v", err)
			_ = os.Remove(output) // This exclusively-owned stage is never a user input.
		}
	}
	return encodeRecordingJoinMode(ctx, ff, parts, output, false)
}

func recordingJoinCanCopyVideo(parts []recordingJoinPart) bool {
	if len(parts) < 2 || len(parts) > recordingJoinBatchSize || parts[0].copySignature == "" {
		return false
	}
	for _, p := range parts {
		if p.copySignature != parts[0].copySignature || !finiteZoom(p.source.FirstPTS) || !finiteZoom(p.duration) || p.duration <= 0 || math.Abs(p.source.FirstPTS) > DefaultZoomSpec().Epsilon || p.source.Width != parts[0].source.Width || p.source.Height != parts[0].source.Height {
			return false
		}
	}
	return true
}

func recordingConcatFile(path string) (string, error) {
	if strings.ContainsAny(path, "\r\n\x00") {
		return "", errors.New("录制片段路径含非法字符")
	}
	return "'" + strings.ReplaceAll(filepath.ToSlash(path), "'", "'\\''") + "'", nil
}

// The video clock is authoritative. AAC packets have priming and a possible
// longer tail, so audio is trimmed on the shared sample clock and encoded once.
// Video packets are copied without decoding, scaling or zooming the original.
func copyRecordingJoinVideo(ctx context.Context, ff string, parts []recordingJoinPart, output string) error {
	return copyRecordingJoinVideoMode(ctx, ff, parts, output, false)
}

func copyRecordingJoinVideoMode(ctx context.Context, ff string, parts []recordingJoinPart, output string, lossless bool) error {
	var list strings.Builder
	list.WriteString("ffconcat version 1.0\n")
	audio, duration := false, 0.0
	for _, p := range parts {
		path, err := recordingConcatFile(p.video)
		if err != nil {
			return err
		}
		fmt.Fprintf(&list, "file %s\nduration %s\n", path, zoomExportNumber(p.duration))
		audio, duration = audio || p.audio, duration+p.duration
	}
	manifest, err := writeExportFilterGraph(output, list.String())
	if err != nil {
		return err
	}
	defer os.Remove(manifest)
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-n", "-copyts", "-f", "concat", "-safe", "0", "-i", manifest}
	if audio {
		var filters, pairs []string
		offset := 0.0
		for i, p := range parts {
			args = append(args, "-threads", "1", "-i", p.video)
			samples := int64(math.Round((offset+p.duration)*48000)) - int64(math.Round(offset*48000))
			input := "anullsrc=r=48000:cl=stereo"
			if p.audio {
				input = fmt.Sprintf("[%d:a:0]asetpts=PTS-(%s)/TB,aresample=48000:async=1:first_pts=0,aformat=sample_fmts=fltp:channel_layouts=stereo,apad", i+1, zoomExportNumber(p.source.FirstPTS))
			}
			label := fmt.Sprintf("a%d", i)
			filters = append(filters, fmt.Sprintf("%s,atrim=end_sample=%d,asetpts=PTS-STARTPTS[%s]", input, samples, label))
			pairs = append(pairs, "["+label+"]")
			offset += p.duration
		}
		filters = append(filters, fmt.Sprintf("%sconcat=n=%d:v=0:a=1[outa]", strings.Join(pairs, ""), len(parts)))
		filter, err := writeExportFilterGraph(output, strings.Join(filters, ";"))
		if err != nil {
			return err
		}
		defer os.Remove(filter)
		args = append(args, "-filter_complex_threads", "1", "-/filter_complex", filter, "-map", "0:v:0", "-map", "[outa]", "-c:v", "copy")
		if lossless {
			args = append(args, "-c:a", "pcm_f32le")
		} else {
			args = append(args, "-c:a", "aac", "-b:a", "192k")
		}
	} else {
		args = append(args, "-map", "0:v:0", "-an", "-c", "copy")
	}
	timeScale := 1000000
	if lossless {
		timeScale = parts[0].copyTimeScale
	}
	args = append(args, "-bsf:v", exportPacketDurationFilter(duration), "-video_track_timescale", strconv.Itoa(timeScale), "-avoid_negative_ts", "disabled", "-movflags", "+faststart", output)
	cmd := exec.CommandContext(ctx, ff, args...)
	hideCommandWindow(cmd)
	data, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("录制视频流拷贝拼接失败：%w：%.1600s", err, data)
	}
	return nil
}

func encodeRecordingJoinMode(ctx context.Context, ff string, parts []recordingJoinPart, output string, lossless bool) error {
	if lossless && recordingJoinCanCopyVideo(parts) {
		if _, err := os.Lstat(output); !os.IsNotExist(err) {
			return fmt.Errorf("合成暂存路径不能覆盖已有文件：%s", output)
		}
		if err := copyRecordingJoinVideoMode(ctx, ff, parts, output, true); err == nil {
			return nil
		} else if ctx.Err() != nil {
			return ctx.Err()
		} else {
			log.Printf("recording lossless video-copy batch unavailable, using compatible encode: %v", err)
			_ = os.Remove(output)
		}
	}
	graph, audio, duration := recordingJoinGraph(parts)
	filter, err := writeExportFilterGraph(output, graph)
	if err != nil {
		return err
	}
	defer os.Remove(filter)
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-n", "-copyts", "-filter_complex_threads", "1"}
	for _, p := range parts {
		args = append(args, "-threads", "1", "-i", p.video)
	}
	args = append(args, "-/filter_complex", filter, "-map", "[outv]")
	if audio {
		args = append(args, "-map", "[outa]")
		if lossless {
			args = append(args, "-c:a", "pcm_f32le")
		} else {
			args = append(args, "-c:a", "aac", "-b:a", "192k")
		}
	} else {
		args = append(args, "-an")
	}
	args = append(args, "-fps_mode", "vfr", "-enc_time_base", "1:1000000", "-c:v", "libx264", "-threads", "1")
	if lossless {
		args = append(args, "-preset", "ultrafast", "-qp", "0")
	} else {
		args = append(args, "-preset", "veryfast", "-crf", "22", "-profile:v", "main", "-g", "30", "-keyint_min", "30")
	}
	args = append(args, "-bf", "0", "-pix_fmt", "yuv420p", "-bsf:v", exportPacketDurationFilter(duration), "-movflags", "+faststart", output)
	cmd := exec.CommandContext(ctx, ff, args...)
	hideCommandWindow(cmd)
	data, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		message := strings.TrimSpace(string(data))
		if len(message) > 1600 {
			message = message[:1600]
		}
		return fmt.Errorf("合成录制片段失败：%w：%s", err, message)
	}
	return nil
}

func recordingJoinedSidecar(parts []recordingJoinPart, source ZoomSource) ZoomSidecar {
	doc := ZoomSidecar{Version: ZoomSidecarVersion, Spec: DefaultZoomSpec(), Source: source, State: "complete", ClockTrusted: true, Events: make([]ZoomEvent, 0)}
	disable := func(reason string) {
		doc.State, doc.ClockTrusted, doc.Events = "disabled", false, make([]ZoomEvent, 0)
		if doc.Warning == "" {
			doc.Warning = "片段放大事件合并后已停用：" + reason
		}
	}
	offset := 0.0
	for i, p := range parts {
		part, err := readRecordingPartSidecar(p)
		if err != nil {
			disable(fmt.Sprintf("第%d段：%v", i+1, err))
			return doc
		}
		if i == 0 {
			doc.Spec = part.Spec
		} else if doc.Spec != part.Spec {
			disable("各片段放大规范不同")
			return doc
		}
		if part.State == "interrupted" {
			doc.State = "interrupted"
		}
		if part.Warning != "" {
			if doc.Warning != "" {
				doc.Warning += "; "
			}
			doc.Warning += part.Warning
		}
		held := false
		for _, event := range part.Events {
			if event.Time >= p.duration && event.Kind == "down" {
				break
			}
			if event.Time > p.duration {
				break
			}
			event.Time += offset
			doc.Events = append(doc.Events, event)
			held = event.Kind == "down"
		}
		if held {
			doc.Events = append(doc.Events, ZoomEvent{Kind: "cancel", Time: offset + p.duration})
		}
		offset += p.duration
	}
	if math.Abs(source.FirstPTS) > doc.Spec.Epsilon {
		disable("合成视频首帧没有归零")
	}
	if err := ValidateZoomSidecar(doc); err != nil {
		disable(err.Error())
	}
	return doc
}

func readRecordingPartSidecar(p recordingJoinPart) (ZoomSidecar, error) {
	var doc ZoomSidecar
	file, err := os.Open(ZoomSidecarPath(p.video))
	if err != nil {
		return doc, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, DefaultZoomSpec().MaxSidecarBytes+1))
	if err != nil {
		return doc, err
	}
	if int64(len(data)) > DefaultZoomSpec().MaxSidecarBytes {
		return doc, errors.New("片段事件文件过大")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&doc); err != nil {
		return doc, err
	}
	var trailing any
	if err = decoder.Decode(&trailing); err != io.EOF {
		return doc, errors.New("片段事件文件有多余内容")
	}
	if err = ValidateZoomSidecar(doc); err != nil {
		return doc, err
	}
	if !sameZoomSource(doc.Source, p.source) || (doc.State != "complete" && doc.State != "interrupted") || !doc.ClockTrusted || math.Abs(doc.Source.FirstPTS) > doc.Spec.Epsilon {
		return doc, errors.New("片段事件未校准或视频身份已改变：" + doc.Warning)
	}
	return doc, nil
}
