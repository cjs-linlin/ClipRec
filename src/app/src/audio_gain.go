package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const audioGainPolicyVersion = 1
const audioGainCeilingDBTP = -1.0

type AudioPrepareJob struct {
	Source string `json:"source"`
	Output string `json:"output"`
}

type AudioPrepareResult struct {
	PlaybackPath       string  `json:"playbackPath"`
	Source             string  `json:"source"`
	SourceBytes        int64   `json:"sourceBytes"`
	SourceModTimeNanos int64   `json:"sourceModTimeNanos"`
	PolicyVersion      int     `json:"policyVersion"`
	Duration           float64 `json:"duration"`
	BaseGain           float64 `json:"baseGain"`
	MaxGain            float64 `json:"maxGain"`
	HasAudio           bool    `json:"hasAudio"`
	Warning            string  `json:"warning"`
}

func exportAudioGain(value *float64) (float64, error) {
	if value == nil {
		return 1, nil
	}
	if math.IsNaN(*value) || math.IsInf(*value, 0) || *value < 0 || *value > 8 {
		return 0, errors.New("音量必须在 0% 到 800% 之间")
	}
	return *value, nil
}

func audioGainVolumeFilter(gain float64) string {
	return "volume=" + strconv.FormatFloat(gain, 'g', 17, 64) + ":precision=double"
}

// Only the CLI owns stdin. Library calls and go tests are controlled by ctx.
func runAudioPrepareCLI(jobPath string, input io.Reader) error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	go func() {
		scanner := bufio.NewScanner(input)
		for scanner.Scan() {
			if strings.EqualFold(strings.TrimSpace(scanner.Text()), "cancel") {
				cancel()
				return
			}
		}
		cancel() // Parent exited or closed its owned pipe.
	}()
	return runAudioPrepareJob(ctx, jobPath)
}

func runAudioPrepareJob(ctx context.Context, jobPath string) error {
	b, err := os.ReadFile(jobPath)
	if err != nil {
		return err
	}
	var job AudioPrepareJob
	if err := json.Unmarshal(b, &job); err != nil {
		return err
	}
	result, err := prepareAudioGain(ctx, job, findProgram("ffmpeg"), findProgram("ffprobe"))
	if err != nil {
		return err // Invalid ownership/source is not a usable fallback.
	}
	b, err = json.Marshal(result)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(jobPath), ".audio-result-*.part")
	if err != nil {
		return err
	}
	path := f.Name()
	defer os.Remove(path)
	_, writeErr := f.Write(b)
	err = errors.Join(writeErr, f.Close())
	if err != nil {
		return err
	}
	if err := os.Rename(path, jobPath+".result.json"); err != nil {
		// A result that was not published must not leave an unowned proxy behind.
		if result.PlaybackPath != result.Source {
			_ = os.Remove(result.PlaybackPath)
		}
		return err
	}
	return nil
}

type audioGainTail struct{ data []byte }

func (b *audioGainTail) Write(p []byte) (int, error) {
	n := len(p)
	const limit = 16384
	if len(p) >= limit {
		b.data = append(b.data[:0], p[len(p)-limit:]...)
	} else {
		if len(b.data)+len(p) > limit {
			b.data = b.data[len(b.data)+len(p)-limit:]
		}
		b.data = append(b.data, p...)
	}
	return n, nil
}

func audioGainCommand(ctx context.Context, program string, stdout io.Writer, args ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, program, args...)
	hideCommandWindow(cmd)
	cmd.WaitDelay = 2 * time.Second
	var stderr audioGainTail
	cmd.Stdout, cmd.Stderr = stdout, &stderr
	err := cmd.Run() // CommandContext kills only our exact child, then Run waits.
	if ctx.Err() != nil {
		return stderr.data, ctx.Err()
	}
	if err != nil {
		return stderr.data, fmt.Errorf("%w: %s", err, strings.TrimSpace(string(stderr.data)))
	}
	return stderr.data, nil
}

type audioGainMedia struct {
	Streams []map[string]json.RawMessage `json:"streams"`
	Format  struct {
		StartTime string `json:"start_time"`
		Duration  string `json:"duration"`
	} `json:"format"`
}

func audioGainField(stream map[string]json.RawMessage, key string) string {
	var value string
	_ = json.Unmarshal(stream[key], &value)
	return value
}

func audioGainNumber(text string) float64 {
	value, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return math.NaN()
	}
	return value
}

func (m audioGainMedia) stream(kind string) map[string]json.RawMessage {
	for _, stream := range m.Streams {
		if audioGainField(stream, "codec_type") == kind {
			return stream
		}
	}
	return nil
}

func (m audioGainMedia) duration() float64 {
	if value := audioGainNumber(audioGainField(m.stream("video"), "duration")); value > 0 {
		return value
	}
	return audioGainNumber(m.Format.Duration)
}

func audioGainProbe(ctx context.Context, probe, path string) (audioGainMedia, error) {
	var data bytes.Buffer
	_, err := audioGainCommand(ctx, probe, &data, "-v", "error", "-show_entries", "stream=codec_type,codec_name,profile,width,height,pix_fmt,sample_aspect_ratio,display_aspect_ratio,color_range,color_space,color_transfer,color_primaries,chroma_location,field_order,time_base,start_time,duration,sample_rate,channels:stream_tags=rotate:stream_side_data=rotation,displaymatrix:format=start_time,duration", "-of", "json", path)
	var info audioGainMedia
	if err == nil {
		err = json.Unmarshal(data.Bytes(), &info)
	}
	if err == nil && (info.stream("video") == nil || !(info.duration() > 0)) {
		err = errors.New("无法确认原视频时长")
	}
	return info, err
}

var audioGainPeakPattern = regexp.MustCompile(`"input_tp"\s*:\s*"([^"]+)"`)

func audioGainTruePeak(ctx context.Context, ff, path string) (float64, error) {
	data, err := audioGainCommand(ctx, ff, io.Discard, "-hide_banner", "-nostdin", "-v", "info", "-i", path, "-map", "0:a:0", "-vn", "-af", "loudnorm=I=-16:TP=-1:LRA=11:print_format=json", "-f", "null", "-")
	if err != nil {
		return 0, err
	}
	match := audioGainPeakPattern.FindSubmatch(data)
	if len(match) != 2 {
		return 0, errors.New("无法读取音频真峰值")
	}
	peak := audioGainNumber(string(match[1]))
	if math.IsNaN(peak) {
		return 0, errors.New("音轨静音或没有可靠音量余量")
	}
	return peak, nil
}

func audioGainPacketDigest(ctx context.Context, probe, path string) ([32]byte, error) {
	hash := sha256.New()
	_, err := audioGainCommand(ctx, probe, hash, "-v", "error", "-select_streams", "v:0", "-show_packets", "-show_data_hash", "sha256", "-show_entries", "packet=pts,dts,duration,size,data_hash", "-of", "compact=p=0:nk=0", path)
	var sum [32]byte
	copy(sum[:], hash.Sum(nil))
	return sum, err
}

func audioGainValidateMedia(original, proxy audioGainMedia) error {
	if proxy.stream("audio") == nil {
		return errors.New("音量代理缺少音轨")
	}
	for _, key := range []string{"sample_rate", "channels"} {
		if !bytes.Equal(original.stream("audio")[key], proxy.stream("audio")[key]) {
			return fmt.Errorf("音量代理改变了音频 %s", key)
		}
	}
	for _, key := range []string{"codec_name", "profile", "width", "height", "pix_fmt", "sample_aspect_ratio", "display_aspect_ratio", "color_range", "color_space", "color_transfer", "color_primaries", "chroma_location", "field_order", "time_base", "tags", "side_data_list"} {
		var a, b any
		_ = json.Unmarshal(original.stream("video")[key], &a)
		_ = json.Unmarshal(proxy.stream("video")[key], &b)
		if !reflect.DeepEqual(a, b) {
			return fmt.Errorf("音量代理改变了画面元数据 %s", key)
		}
	}
	closeEnough := func(a, b string, tolerance float64) bool {
		x, y := audioGainNumber(a), audioGainNumber(b)
		return !math.IsNaN(x) && !math.IsNaN(y) && math.Abs(x-y) <= tolerance
	}
	for _, kind := range []string{"video", "audio"} {
		for _, field := range []string{"start_time", "duration"} {
			tolerance := 0.025 // One AAC frame including container rounding.
			if kind == "video" {
				tolerance = 0.000002
			}
			if !closeEnough(audioGainField(original.stream(kind), field), audioGainField(proxy.stream(kind), field), tolerance) {
				return fmt.Errorf("音量代理改变了%s的%s", kind, field)
			}
		}
	}
	if !closeEnough(original.Format.StartTime, proxy.Format.StartTime, .025) || !closeEnough(original.Format.Duration, proxy.Format.Duration, .025) {
		return errors.New("音量代理的完整时间线不一致")
	}
	return nil
}

func prepareAudioGain(ctx context.Context, job AudioPrepareJob, ff, probe string) (AudioPrepareResult, error) {
	result := AudioPrepareResult{PolicyVersion: audioGainPolicyVersion, BaseGain: 1, MaxGain: 1}
	if job.Source == "" || job.Output == "" {
		return result, errors.New("缺少音量准备输入或自有输出路径")
	}
	source, err := filepath.Abs(job.Source)
	if err != nil {
		return result, err
	}
	source, err = filepath.EvalSymlinks(source)
	if err != nil {
		return result, err
	}
	st, err := os.Stat(source)
	if err != nil || !st.Mode().IsRegular() {
		return result, errors.New("原视频不存在或不是文件")
	}
	result.Source, result.PlaybackPath = source, source
	result.SourceBytes, result.SourceModTimeNanos = st.Size(), st.ModTime().UnixNano()
	fallback := func(cause error) (AudioPrepareResult, error) {
		result.Warning = "音量放大未准备，使用原片 100%：" + cause.Error()
		return result, nil
	}
	output, err := filepath.Abs(job.Output)
	if err != nil {
		return fallback(err)
	}
	if strings.EqualFold(filepath.Clean(source), filepath.Clean(output)) {
		return fallback(errors.New("代理不能覆盖原视频"))
	}
	if _, err := os.Lstat(output); err == nil || !os.IsNotExist(err) {
		return fallback(errors.New("代理输出已存在，未覆盖"))
	}
	if ff == "" || probe == "" {
		return fallback(errors.New("未找到 FFmpeg 或 ffprobe"))
	}
	info, err := audioGainProbe(ctx, probe, source)
	if err != nil {
		return fallback(err)
	}
	result.Duration, result.HasAudio = info.duration(), info.stream("audio") != nil
	if !result.HasAudio {
		result.Warning = "原视频没有音轨。"
		return result, nil
	}
	peak, err := audioGainTruePeak(ctx, ff, source)
	if err != nil {
		return fallback(err)
	}
	base := math.Min(8, math.Pow(10, (audioGainCeilingDBTP-peak)/20))
	if !(base >= 1.01) {
		return fallback(errors.New("原片没有可靠的放大余量"))
	}
	digest, err := audioGainPacketDigest(ctx, probe, source)
	if err != nil {
		return fallback(err)
	}
	stage, err := os.MkdirTemp(filepath.Dir(output), ".audio-prepare-")
	if err != nil {
		return fallback(err)
	}
	defer os.RemoveAll(stage) // Only this exact directory was created by us.
	partial := filepath.Join(stage, "proxy.part.mp4")
	for attempt := 0; attempt < 2; attempt++ {
		args := []string{"-hide_banner", "-nostdin", "-v", "error", "-y", "-copyts", "-i", source, "-map", "0:v:0", "-map", "0:a:0", "-map_metadata", "0", "-map_metadata:s:v:0", "0:s:v:0", "-c:v", "copy", "-copytb", "1", "-avoid_negative_ts", "disabled", "-af", audioGainVolumeFilter(base), "-c:a", "aac", "-b:a", "192k", "-movflags", "+faststart"}
		if clock := strings.Split(audioGainField(info.stream("video"), "time_base"), "/"); len(clock) == 2 && clock[0] == "1" {
			args = append(args, "-video_track_timescale", clock[1])
		}
		args = append(args, "-f", "mp4", partial)
		if _, err := audioGainCommand(ctx, ff, io.Discard, args...); err != nil {
			return fallback(err)
		}
		proxyInfo, err := audioGainProbe(ctx, probe, partial)
		if err != nil {
			return fallback(err)
		}
		if err := audioGainValidateMedia(info, proxyInfo); err != nil {
			return fallback(err)
		}
		proxyDigest, err := audioGainPacketDigest(ctx, probe, partial)
		if err != nil || digest != proxyDigest {
			return fallback(errors.New("音量代理的视频包或 PTS 不一致"))
		}
		verifiedPeak, err := audioGainTruePeak(ctx, ff, partial)
		if err != nil {
			return fallback(err)
		}
		if verifiedPeak > audioGainCeilingDBTP {
			base *= math.Pow(10, (audioGainCeilingDBTP-verifiedPeak-1)/20)
			if attempt == 1 || base < 1.01 {
				return fallback(errors.New("音量代理未通过真峰值安全检查"))
			}
			continue
		}
		current, err := os.Stat(source)
		if err != nil || current.Size() != st.Size() || current.ModTime().UnixNano() != st.ModTime().UnixNano() || !os.SameFile(st, current) {
			return fallback(errors.New("准备期间原视频已变化"))
		}
		if err := ctx.Err(); err != nil {
			return fallback(err)
		}
		// Reserve the exact destination; no pre-existing user file is overwritten.
		reservation, err := os.OpenFile(output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return fallback(err)
		}
		if err := reservation.Close(); err != nil {
			_ = os.Remove(output)
			return fallback(err)
		}
		if err := os.Rename(partial, output); err != nil {
			_ = os.Remove(output)
			return fallback(err)
		}
		result.PlaybackPath, result.BaseGain = output, base
		result.MaxGain = math.Floor(base*100) / 100
		return result, nil
	}
	return fallback(errors.New("音量准备未完成"))
}
