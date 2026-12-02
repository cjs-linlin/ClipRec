package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// Probe only the first decoded presentation frame, not the whole recording.
func probeZoomSource(probe, video string) (ZoomSource, error) {
	return probeZoomSourceContext(context.Background(), probe, video)
}

func probeZoomSourceContext(ctx context.Context, probe, video string) (ZoomSource, error) {
	st, err := os.Stat(video)
	if err != nil || st.IsDir() {
		return ZoomSource{}, fmt.Errorf("原视频不存在")
	}
	cmd := exec.CommandContext(ctx, probe, "-v", "error", "-select_streams", "v:0", "-read_intervals", "%+#1", "-show_frames", "-show_entries", "stream=width,height:format=duration:frame=best_effort_timestamp_time", "-of", "json", video)
	hideCommandWindow(cmd)
	b, err := cmd.Output()
	if err != nil {
		return ZoomSource{}, fmt.Errorf("无法核对放大事件的视频时间: %w", err)
	}
	var result struct {
		Streams []struct{ Width, Height int } `json:"streams"`
		Format  struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Frames []struct {
			Time string `json:"best_effort_timestamp_time"`
		} `json:"frames"`
	}
	if err = json.Unmarshal(b, &result); err != nil {
		return ZoomSource{}, err
	}
	if len(result.Streams) != 1 || len(result.Frames) == 0 {
		return ZoomSource{}, fmt.Errorf("视频缺少首帧校准信息")
	}
	duration, e1 := strconv.ParseFloat(result.Format.Duration, 64)
	first, e2 := strconv.ParseFloat(result.Frames[0].Time, 64)
	if e1 != nil || e2 != nil || math.IsNaN(duration) || math.IsInf(duration, 0) || duration <= 0 || math.IsNaN(first) || math.IsInf(first, 0) || first < 0 || result.Streams[0].Width < 2 || result.Streams[0].Height < 2 {
		return ZoomSource{}, fmt.Errorf("视频尺寸或时间信息无效")
	}
	return ZoomSource{Name: filepath.Base(video), Bytes: st.Size(), ModTimeNanos: st.ModTime().UnixNano(), Width: result.Streams[0].Width, Height: result.Streams[0].Height, Duration: duration, FirstPTS: first}, nil
}

func loadVideoZoom(video, probe string) (ZoomProgram, string) {
	if _, err := os.Stat(ZoomSidecarPath(video)); os.IsNotExist(err) {
		return ZoomProgram{}, ""
	}
	source, err := probeZoomSource(probe, video)
	if err != nil {
		return ZoomProgram{}, "放大效果已停用：" + err.Error()
	}
	return ReadZoomSidecar(video, source)
}

// Offline child protocol shared by the WPF preview and media export.
func runZoomModelJob(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var job struct{ Source, Output string }
	if err = json.Unmarshal(b, &job); err != nil {
		return err
	}
	if job.Source == "" || job.Output == "" {
		return fmt.Errorf("缺少放大模型路径")
	}
	source, _ := filepath.Abs(job.Source)
	output, _ := filepath.Abs(job.Output)
	if strings.EqualFold(source, output) || strings.EqualFold(ZoomSidecarPath(source), output) {
		return fmt.Errorf("模型输出不能覆盖视频或事件文件")
	}
	program, warning := loadVideoZoom(job.Source, findProgram("ffprobe"))
	b, err = json.Marshal(struct {
		Program ZoomProgram `json:"program"`
		Warning string      `json:"warning"`
	}{program, warning})
	if err != nil {
		return err
	}
	return os.WriteFile(job.Output, b, 0600)
}
