package main

import (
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
	"sync"
)

type WaveJob struct {
	Source string `json:"source"`
	Output string `json:"output"`
}

func waveJob(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var job WaveJob
	if err = json.Unmarshal(b, &job); err != nil {
		return err
	}
	if job.Source == "" || job.Output == "" {
		return errors.New("缺少波形路径")
	}
	probe := findProgram("ffprobe")
	audio, err := hasAudio(probe, job.Source)
	if err != nil {
		return err
	}
	if !audio {
		return os.WriteFile(job.Output, []byte("[]"), 0600)
	}
	ff := findProgram("ffmpeg")
	if ff == "" {
		return errors.New("未找到 ffmpeg")
	}
	duration := mediaDuration(probe, job.Source)
	if duration <= 0 {
		return errors.New("无法读取视频时长")
	}
	filter := fmt.Sprintf("aresample=async=1:first_pts=0,apad,atrim=duration=%.6f,aformat=channel_layouts=mono,aeval=abs(val(0)),aresample=100", duration)
	cmd := exec.Command(ff, "-v", "error", "-i", job.Source, "-vn", "-af", filter, "-f", "s16le", "-acodec", "pcm_s16le", "-")
	hideCommandWindow(cmd)
	data, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("波形提取失败: %w", err)
	}
	samples := len(data) / 2
	bins := 1000
	if samples < bins {
		bins = samples
	}
	peaks := make([]float64, bins)
	for i := 0; i < samples; i++ {
		v := math.Abs(float64(int16(binary.LittleEndian.Uint16(data[i*2:])))) / 32768
		idx := i * bins / samples
		if v > peaks[idx] {
			peaks[idx] = v
		}
	}
	out, err := json.Marshal(peaks)
	if err != nil {
		return err
	}
	return os.WriteFile(job.Output, out, 0600)
}

const version = "0.2.0"

type Segment struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}
type PointRect struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}
type App struct {
	mu                                                             sync.RWMutex
	ffmpeg, ffprobe, recordings, exports, currentVideo, lastOutput string
	recording                                                      bool
	activeRect                                                     PointRect
}

var app *App

func newApp() (*App, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	local := filepath.Join(base, "ClipRec", "Recordings")
	export := `D:\downloads\ClipRec`
	if err := os.MkdirAll(local, 0755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(export, 0755); err != nil {
		return nil, err
	}
	return &App{ffmpeg: findProgram("ffmpeg"), ffprobe: findProgram("ffprobe"), recordings: local, exports: export}, nil
}
func findProgram(name string) string {
	ex, _ := os.Executable()
	dir := filepath.Dir(ex)
	suffix := ""
	if filepath.Ext(ex) == ".exe" {
		suffix = ".exe"
	}
	checks := []string{filepath.Join(dir, name+suffix), filepath.Join(dir, "tools", name+suffix)}
	for _, p := range checks {
		if st, e := os.Stat(p); e == nil && !st.IsDir() {
			return p
		}
	}
	if p, e := exec.LookPath(name); e == nil {
		return p
	}
	return ""
}
func mediaDuration(probe, path string) float64 {
	if probe == "" {
		return 0
	}
	b, e := exec.Command(probe, "-v", "error", "-show_entries", "format=duration", "-of", "default=noprint_wrappers=1:nokey=1", path).Output()
	if e != nil {
		return 0
	}
	f, _ := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
	return f
}
func validateSegments(s []Segment, dur float64) error {
	if len(s) == 0 || len(s) > 200 {
		return fmt.Errorf("需要保留 1–200 个片段")
	}
	prev := -1.0
	for _, c := range s {
		if math.IsNaN(c.Start) || math.IsNaN(c.End) || math.IsInf(c.Start, 0) || math.IsInf(c.End, 0) {
			return errors.New("时间戳非法")
		}
		if c.Start < 0 || c.End-c.Start < 0.08 || c.Start < prev-0.00001 {
			return errors.New("片段范围非法或顺序错误")
		}
		if dur > 0 && c.End > dur+0.3 {
			return errors.New("时间超出原视频时长")
		}
		prev = c.End
	}
	return nil
}
func hasAudio(probe, input string) (bool, error) {
	if probe == "" {
		return false, errors.New("未找到 ffprobe，无法检查音轨")
	}
	cmd := exec.Command(probe, "-v", "error", "-select_streams", "a:0", "-show_entries", "stream=index", "-of", "csv=p=0", input)
	hideCommandWindow(cmd)
	b, err := cmd.Output()
	if err != nil {
		return false, fmt.Errorf("无法检查音轨: %w", err)
	}
	return strings.TrimSpace(string(b)) != "", nil
}

func validVideo(probe, input string) bool {
	if probe == "" {
		return false
	}
	cmd := exec.Command(probe, "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=codec_type:format=duration", "-of", "json", input)
	hideCommandWindow(cmd)
	b, err := cmd.Output()
	if err != nil {
		return false
	}
	var result struct {
		Streams []struct {
			Codec string `json:"codec_type"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if json.Unmarshal(b, &result) != nil || len(result.Streams) == 0 || result.Streams[0].Codec != "video" {
		return false
	}
	duration, err := strconv.ParseFloat(result.Format.Duration, 64)
	return err == nil && duration > 0 && !math.IsNaN(duration) && !math.IsInf(duration, 0)
}

type CropRect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

func validCrop(c *CropRect) bool {
	if c == nil {
		return true
	}
	for _, v := range []float64{c.X, c.Y, c.W, c.H} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return c.X >= 0 && c.Y >= 0 && c.W > 0 && c.H > 0 && c.X+c.W <= 1.000001 && c.Y+c.H <= 1.000001
}
func runExport(ff, input, out string, s []Segment, speed float64, height, fps int, audio bool, crop *CropRect) error {
	filters := make([]string, 0, len(s)+1)
	parts := make([]string, 0, len(s))
	var audioParts []string
	for i, c := range s {
		tag := fmt.Sprintf("v%d", i)
		filters = append(filters, fmt.Sprintf("[0:v]trim=start=%.6f:end=%.6f,settb=AVTB,setpts=(PTS-STARTPTS)/%.6f[%s]", c.Start, c.End, speed, tag))
		parts = append(parts, "["+tag+"]")
		if audio {
			atag := fmt.Sprintf("a%d", i)
			filters = append(filters, fmt.Sprintf("[0:a:0]aresample=async=1:first_pts=0,apad,atrim=start=%.6f:end=%.6f,asetpts=PTS-STARTPTS,atempo=%.6f[%s]", c.Start, c.End, speed, atag))
			audioParts = append(audioParts, "["+atag+"]")
		}
	}
	if len(s) > 1 {
		filters = append(filters, strings.Join(parts, "")+fmt.Sprintf("concat=n=%d:v=1:a=0[joined]", len(s)))
	} else {
		filters = append(filters, "[v0]null[joined]")
	}
	post := []string{}
	if crop != nil {
		post = append(post, fmt.Sprintf("crop=w='max(2,trunc(iw*%.8f/2)*2)':h='max(2,trunc(ih*%.8f/2)*2)':x='min(iw-ow,trunc(iw*%.8f/2)*2)':y='min(ih-oh,trunc(ih*%.8f/2)*2)'", crop.W, crop.H, crop.X, crop.Y))
	}
	if height > 0 {
		post = append(post, fmt.Sprintf("scale=-2:%d", height))
	}
	if fps > 0 {
		post = append(post, fmt.Sprintf("fps=%d", fps))
	}
	if len(post) == 0 {
		post = append(post, "null")
	}
	filters = append(filters, "[joined]"+strings.Join(post, ",")+"[outv]")
	if audio {
		if len(audioParts) > 1 {
			filters = append(filters, strings.Join(audioParts, "")+fmt.Sprintf("concat=n=%d:v=0:a=1[outa]", len(audioParts)))
		} else {
			filters = append(filters, "[a0]anull[outa]")
		}
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-y", "-i", input, "-filter_complex", strings.Join(filters, ";"), "-map", "[outv]"}
	if audio {
		args = append(args, "-map", "[outa]", "-c:a", "aac", "-b:a", "192k")
	} else {
		args = append(args, "-an")
	}
	args = append(args, "-fps_mode", "vfr", "-enc_time_base", "1:1000000", "-c:v", "libx264", "-preset", "veryfast", "-crf", "22", "-pix_fmt", "yuv420p", "-movflags", "+faststart", out)
	cmd := exec.Command(ff, args...)
	hideCommandWindow(cmd)
	b, err := cmd.CombinedOutput()
	if err != nil {
		os.Remove(out)
		msg := strings.TrimSpace(string(b))
		if len(msg) > 1200 {
			msg = msg[:1200]
		}
		return fmt.Errorf("%w: %s", err, msg)
	}
	return nil
}

type ExportJob struct {
	Source   string    `json:"source"`
	Output   string    `json:"output"`
	Segments []Segment `json:"segments"`
	Speed    float64   `json:"speed"`
	Height   int       `json:"height"`
	FPS      int       `json:"fps"`
	Crop     *CropRect `json:"crop,omitempty"`
	Mute     bool      `json:"mute,omitempty"`
}

func renderJob(jobPath string) error {
	b, err := os.ReadFile(jobPath)
	if err != nil {
		return err
	}
	var job ExportJob
	if err := json.Unmarshal(b, &job); err != nil {
		return err
	}
	if job.Source == "" || job.Output == "" {
		return fmt.Errorf("缺少源视频或输出路径")
	}
	st, err := os.Stat(job.Source)
	if err != nil || st.IsDir() {
		return fmt.Errorf("原视频不存在")
	}
	ff := findProgram("ffmpeg")
	if ff == "" {
		return fmt.Errorf("未安装 FFmpeg，请运行 Install-FFmpeg.ps1")
	}
	dur := mediaDuration(findProgram("ffprobe"), job.Source)
	if err := validateSegments(job.Segments, dur); err != nil {
		return err
	}
	if job.Speed == 0 {
		job.Speed = 1
	}
	if math.IsNaN(job.Speed) || math.IsInf(job.Speed, 0) || job.Speed < 0.5 || job.Speed > 2 {
		return fmt.Errorf("倍速必须在 0.5 到 2 之间")
	}
	if job.Height != 0 && job.Height != 720 && job.Height != 1080 {
		return fmt.Errorf("不支持的输出分辨率")
	}
	if job.FPS != 0 && job.FPS != 24 && job.FPS != 30 && job.FPS != 60 {
		return fmt.Errorf("不支持的帧率")
	}
	if !validCrop(job.Crop) {
		return fmt.Errorf("画面裁剪范围无效")
	}
	if err := os.MkdirAll(filepath.Dir(job.Output), 0755); err != nil {
		return err
	}
	audio, err := hasAudio(findProgram("ffprobe"), job.Source)
	if err != nil {
		return err
	}
	return runExport(ff, job.Source, job.Output, job.Segments, job.Speed, job.Height, job.FPS, audio && !job.Mute, job.Crop)
}
