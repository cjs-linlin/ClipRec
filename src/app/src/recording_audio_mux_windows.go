//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

func recordingAudioMuxArgs(video, raw, stage string, f recordingAudioFormat, offsetSeconds, duration, firstPTS float64, mic bool) ([]string, error) {
	if !finiteZoom(offsetSeconds) || !finiteZoom(duration) || duration <= 0 || duration > float64(math.MaxInt64)/48000 || math.Abs(offsetSeconds) > 60 {
		return nil, errors.New("音频对齐参数无效")
	}
	samples := int64(math.Round(duration * 48000))
	offset := int64(math.Round(offsetSeconds * float64(f.Rate)))
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y", "-copyts", "-i", video, "-f", f.rawName(), "-ar", strconv.Itoa(f.Rate), "-ac", strconv.Itoa(f.Channels)}
	if f.ChannelMask != 0 {
		args = append(args, "-channel_layout", fmt.Sprintf("0x%x", f.ChannelMask))
	}
	args = append(args, "-i", raw)
	chain := fmt.Sprintf("[1:a:0]atrim=start_sample=%d,asetpts=PTS-STARTPTS", max(int64(0), offset))
	if offset < 0 {
		chain += fmt.Sprintf(",adelay=%dS:all=1", -offset)
	}
	chain += fmt.Sprintf(",aresample=48000,apad,atrim=end_sample=%d,asetpts=N/SR/TB[sys]", samples)
	output := "[sys]"
	if mic {
		// Existing dshow timestamps retain their offset from video, including
		// leading silence. STARTPTS would incorrectly pull a late mic forward.
		chain += fmt.Sprintf(";[0:a:0]asetpts=PTS-%.12f/TB,aresample=48000:first_pts=0,apad,atrim=end_sample=%d[mic];[sys][mic]amix=inputs=2:duration=longest:normalize=0,atrim=end_sample=%d[a]", firstPTS, samples, samples)
		output = "[a]"
	}
	args = append(args, "-filter_complex", chain, "-map", "0:v:0", "-map", output, "-c:v", "copy", "-c:a", "aac", "-b:a", "192k", "-ar", "48000", "-ac", "2", "-avoid_negative_ts", "disabled", "-movflags", "+faststart", stage)
	return args, nil
}

func (a *recordingAudioCapture) saveRecovery(ctx context.Context, source recordingJoinPart, firstUTC time.Time, cause error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	file, err := os.OpenFile(a.path+".json", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	a.recoveryOwned = true
	doc := struct {
		Version                                 int
		Format                                  recordingAudioFormat
		AudioAnchorUTCNano, AudioAnchorQPC100ns int64
		VideoFirstUTCNano                       int64
		VideoDuration, VideoFirstPTS            float64
		Reason                                  string
	}{Version: 1, Format: a.format, AudioAnchorUTCNano: a.anchor.at.UnixNano(), AudioAnchorQPC100ns: a.anchor.qpc100ns, VideoDuration: source.duration, VideoFirstPTS: source.source.FirstPTS}
	if !firstUTC.IsZero() {
		doc.VideoFirstUTCNano = firstUTC.UnixNano()
	}
	if cause != nil {
		doc.Reason = cause.Error()
	}
	err = json.NewEncoder(file).Encode(doc)
	return errors.Join(err, file.Close())
}

// Reuse the already context-probed final identity after the mux replacement;
// no uncancellable second ffprobe and no stale pre-mux Bytes/mtime sidecar.
func finalizeRecordingAudioZoom(ctx context.Context, z *recordingZoomCapture, source ZoomSource, at time.Time, interrupted, valid bool) error {
	z.finalOnce.Do(func() {
		defer close(z.done)
		z.finishInput(at)
		var err error
		if !valid {
			err = errors.New("录制未生成有效视频")
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		doc := z.finalizedDocument(source, err, interrupted)
		if e := os.WriteFile(filepath.Join(filepath.Dir(z.video), "last-recording.log"), z.stderr.bytes(), 0600); e != nil {
			log.Printf("recording zoom diagnostic log: %v", e)
		}
		z.finalErr = errors.Join(err, z.writer.finish(doc))
		if !doc.ClockTrusted {
			z.finalErr = errors.Join(z.finalErr, errors.New(doc.Warning))
		}
	})
	return z.finalErr
}

// CommandContext.Run performs both termination and Wait on cancellation. The
// part's cancellation barrier stays live across probing and this second child.
func muxRecordingAudio(ctx context.Context, ff, probe, video string, a *recordingAudioCapture, info recordingJoinPart, firstUTC, ended time.Time) error {
	offset, err := a.anchor.videoOffset(firstUTC, ended)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(video), ".cliprec-audio-*.mp4")
	if err != nil {
		return err
	}
	stage := file.Name()
	if err = file.Close(); err != nil {
		_ = os.Remove(stage)
		return err
	}
	defer os.Remove(stage)
	args, err := recordingAudioMuxArgs(video, a.path, stage, a.format, offset.Seconds(), info.duration, info.source.FirstPTS, info.audio)
	if err != nil {
		return err
	}
	if err = runRecordingAudioCommand(ctx, ff, args...); err != nil {
		return err
	}
	validated, err := probeRecordingJoinPart(ctx, probe, stage)
	if err != nil {
		return err
	}
	if !validated.audio || math.Abs(validated.duration-info.duration) > 1e-7 || math.Abs(validated.source.FirstPTS-info.source.FirstPTS) > 1e-7 || validated.source.Width != info.source.Width || validated.source.Height != info.source.Height {
		return errors.New("声音合入后视频时间或画面参数不一致，已保留原片")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	// On Windows os.Rename replaces an existing ordinary file on the same
	// volume. The raw remains available until this replacement has succeeded.
	if err = os.Rename(stage, video); err != nil {
		return fmt.Errorf("替换含声音片段失败：%w", err)
	}
	return nil
}

func runRecordingAudioCommand(ctx context.Context, executable string, args ...string) error {
	cmd := exec.CommandContext(ctx, executable, args...)
	hideCommandWindow(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("合入系统声音失败：%w；%s", err, stderr.String())
	}
	return nil
}
