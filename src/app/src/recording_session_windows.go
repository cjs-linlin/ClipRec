//go:build windows

package main

import (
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
	"sync"
	"time"
)

var captureSession *recordingSession // UI-owned; session state has its own lock.
var captureBoundPart *nativeRecordingPart

type nativeRecordingPart struct {
	mu                     sync.Mutex
	cmd                    *exec.Cmd
	stdin                  io.WriteCloser
	zoom                   *recordingZoomCapture
	probe, video           string
	started                bool
	stopWanted, killWanted bool
	stopOnce, killOnce     sync.Once
	waitErr                error             // worker-owned, after wait returns.
	metadata               recordingJoinPart // worker-owned, after finish returns.
	stopAt                 time.Time
}

// Claim exact paths before registering them for cleanup. Failed reservations
// leave pre-existing personal files untouched, including a colliding sidecar.
func reserveRecordingFiles(video string) error {
	videoFile, err := os.OpenFile(video, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err = videoFile.Close(); err != nil {
		_ = os.Remove(video)
		return err
	}
	events, err := os.OpenFile(ZoomSidecarPath(video), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		_ = os.Remove(video)
		return err
	}
	if err = events.Close(); err != nil {
		_ = os.Remove(video)
		_ = os.Remove(ZoomSidecarPath(video))
	}
	return err
}

func newNativeRecordingPart(ff, probe, video string, region PointRect, args []string) (recordingSessionPart, error) {
	if err := reserveRecordingFiles(video); err != nil {
		return nil, err
	}
	cmd := exec.Command(ff, append(append([]string(nil), args...), video)...)
	hideCommandWindow(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		_ = os.Remove(video)
		_ = os.Remove(ZoomSidecarPath(video))
		return nil, err
	}
	z := newRecordingZoomCapture(video, region, time.Now())
	cmd.Stderr = &z.stderr
	return &nativeRecordingPart{cmd: cmd, stdin: stdin, zoom: z, probe: probe, video: video}, nil
}

func (p *nativeRecordingPart) start() error {
	p.mu.Lock()
	if p.killWanted {
		p.mu.Unlock()
		_ = p.stdin.Close()
		return context.Canceled
	}
	err := p.cmd.Start()
	p.started = err == nil
	stop, kill := p.stopWanted, p.killWanted
	p.mu.Unlock()
	if err != nil {
		_ = p.stdin.Close()
		return err
	}
	if kill {
		p.cancel()
	} else if stop {
		p.stop()
	}
	return nil
}

func (p *nativeRecordingPart) wait() error {
	p.waitErr = p.cmd.Wait()
	p.mu.Lock()
	stopAt := p.stopAt
	p.mu.Unlock()
	if !stopAt.IsZero() {
		log.Printf("editor-startup phase=ffmpeg-finalize ms=%.3f", float64(time.Since(stopAt).Microseconds())/1000)
	}
	_ = p.stdin.Close()
	return p.waitErr
}

func (p *nativeRecordingPart) stop() {
	p.mu.Lock()
	p.stopWanted = true
	if p.stopAt.IsZero() {
		p.stopAt = time.Now()
	}
	started := p.started
	p.mu.Unlock()
	if started {
		p.stopOnce.Do(func() {
			// A blocked encoder stdin cannot block the UI or a later cancel.
			go func() {
				_, _ = p.stdin.Write([]byte("q\n"))
				_ = p.stdin.Close()
			}()
		})
	}
}

func (p *nativeRecordingPart) cancel() {
	p.mu.Lock()
	p.killWanted = true
	started := p.started
	p.mu.Unlock()
	if started {
		p.killOnce.Do(func() {
			_ = p.cmd.Process.Kill()
			_ = p.stdin.Close()
		})
	}
}

func (p *nativeRecordingPart) finish(at time.Time, canceled bool) recordingPartResult {
	startedFinish := time.Now()
	p.zoom.finishInput(at)
	log.Printf("editor-startup phase=input-cleanup ms=%.3f", float64(time.Since(startedFinish).Microseconds())/1000)
	p.mu.Lock()
	started := p.started
	p.mu.Unlock()
	result := recordingPartResult{}
	if started && !canceled {
		probeStart := time.Now()
		metadata, err := probeRecordingJoinPart(context.Background(), p.probe, p.video)
		log.Printf("editor-startup phase=ffprobe ms=%.3f", float64(time.Since(probeStart).Microseconds())/1000)
		duration := metadata.duration
		if err != nil {
			result.err = err
		} else if duration <= 0 || math.IsNaN(duration) || math.IsInf(duration, 0) {
			result.err = errors.New("录制片段没有有效媒体时长")
		} else {
			result.duration = time.Duration(duration * float64(time.Second))
			p.metadata = metadata
		}
	}
	valid := result.duration > 0 && result.err == nil
	var source *ZoomSource
	if valid {
		source = &p.metadata.source
	}
	if err := p.zoom.finalizeWithSource(p.probe, at, p.waitErr != nil, valid, source); err != nil && !canceled {
		result.warning = err
	}
	if err := p.zoom.previewError(); err != nil && !canceled {
		result.warning = errors.Join(result.warning, err)
	}
	return result
}

func recordingCapturePaused() bool {
	if captureSession == nil {
		return false
	}
	phase := captureSession.snapshot().phase
	return phase == recordingSessionPausing || phase == recordingSessionPaused
}

func recordingCaptureBusy() bool {
	if captureSession == nil || !captureSession.pending() {
		return false
	}
	phase := captureSession.snapshot().phase
	return phase != recordingSessionRecording && phase != recordingSessionPaused
}

func recordingElapsed() time.Duration {
	if captureSession != nil {
		return captureSession.snapshot().elapsed
	}
	if startedAt.IsZero() {
		return 0
	}
	return max(time.Duration(0), time.Since(startedAt))
}

func startCapture() {
	if closingForClickFeedback || captureStopping || (captureSession != nil && captureSession.pending()) {
		return
	}
	if !clickFeedbackIdle() || recordingZoomPending() {
		msgbox("正在清理上一次录制，请稍候再录制。")
		return
	}
	app.ffmpeg, app.ffprobe = findProgram("ffmpeg"), findProgram("ffprobe")
	if app.ffmpeg == "" || app.ffprobe == "" {
		msgbox("没有找到 ffmpeg.exe 或 ffprobe.exe。请将它们放在程序目录或 tools 目录中。参见 README。")
		return
	}
	r := selected
	if r.W < 180 || r.H < 120 {
		return
	}
	args := []string{"-hide_banner", "-loglevel", "info", "-debug_ts", "-y", "-f", "gdigrab", "-draw_mouse", "1", "-framerate", "30", "-offset_x", fmt.Sprint(r.X), "-offset_y", fmt.Sprint(r.Y), "-video_size", fmt.Sprintf("%dx%d", r.W, r.H), "-i", "desktop"}
	var settings struct{ Mic, System string }
	if b, err := os.ReadFile(audioConfigPath()); err == nil {
		if err = json.Unmarshal(b, &settings); err != nil {
			msgbox("录音设置无效，请重新设置。")
			return
		}
	} else if !os.IsNotExist(err) {
		msgbox("无法读取录音设置：" + err.Error())
		return
	}
	devices := []string{}
	if settings.Mic != "" {
		devices = append(devices, settings.Mic)
	}
	if settings.System != "" && settings.System != settings.Mic {
		devices = append(devices, settings.System)
	}
	for _, device := range devices {
		args = append(args, "-thread_queue_size", "1024", "-f", "dshow", "-i", "audio="+device)
	}
	args = append(args, "-map", "0:v:0")
	switch len(devices) {
	case 1:
		args = append(args, "-map", "1:a:0", "-c:a", "aac", "-b:a", "192k")
	case 2:
		args = append(args, "-filter_complex", "[1:a:0][2:a:0]amix=inputs=2:duration=longest:normalize=0[a]", "-map", "[a]", "-c:a", "aac", "-b:a", "192k")
	default:
		args = append(args, "-an")
	}
	args = append(args, recordingVideoCompatibilityArgs()...)
	filename := filepath.Join(app.recordings, "recording-"+time.Now().Format("20060102-150405.000000000")+".mp4")
	if err := reserveRecordingFiles(filename); err != nil {
		msgbox("无法创建录制文件：" + err.Error())
		return
	}
	ff, probe, target := app.ffmpeg, app.ffprobe, hostWnd
	// Session factory, finish and join run on the same worker. No UI/input
	// thread touches this metadata map.
	completedParts := make(map[string]*nativeRecordingPart)
	s := newRecordingSession(filename, recordingSessionOps{
		part: func(path string) (recordingSessionPart, error) {
			part, err := newNativeRecordingPart(ff, probe, path, r, args)
			if p, ok := part.(*nativeRecordingPart); ok {
				completedParts[path] = p
			}
			return part, err
		},
		join: func(ctx context.Context, parts []string, output string) error {
			started := time.Now()
			metadata := make([]recordingJoinPart, 0, len(parts))
			for _, path := range parts {
				metadata = append(metadata, completedParts[path].metadata)
			}
			err := joinReservedRecordingPartsCachedContext(ctx, ff, probe, metadata, output)
			log.Printf("editor-startup phase=join parts=%d ms=%.3f", len(parts), float64(time.Since(started).Microseconds())/1000)
			return err
		},
		changed: func() {
			if ok, _, err := pPostMessage.Call(target, WM_CAPTURE_STARTED, 0, 0); ok == 0 {
				log.Printf("capture state notification pid=%d failed: %v", os.Getpid(), err)
			}
		},
		ended: func() { call(pPostMessage, target, WM_FINISHED, 0, 0) },
	})
	clearOverlay()
	captureSession, captureBoundPart, captureZoom = s, nil, nil
	captureLaunchAt, startedAt = time.Now(), time.Now()
	captureStarting, captureStopping, captureStopRequested = true, false, false
	app.mu.Lock()
	app.recording, app.currentVideo, app.activeRect = true, "", r
	app.mu.Unlock()
	showFrame()
	createBar(true)
	go s.run()
}

func retireCaptureTools() {
	if captureSession != nil {
		if p, ok := captureSession.snapshot().active.(*nativeRecordingPart); ok {
			p.zoom.sealInput(time.Now())
		}
	}
	stopRecordingClickFeedback()
	cleanupRecordingTools()
}

func pauseCapture() {
	if captureSession == nil || closingForClickFeedback {
		return
	}
	if !captureSession.pause() {
		return
	}
	if recordingCapturePaused() {
		retireCaptureTools()
	}
	updateCaptureSessionUI()
}

func stopCapture() {
	if captureSession == nil || !captureSession.stop() {
		return
	}
	captureStopAt = time.Now()
	retireCaptureTools()
	clearFrames()
	updateCaptureSessionUI()
}

func cancelCapture() {
	if captureSession == nil || !captureSession.cancel() {
		return
	}
	retireCaptureTools()
	clearFrames()
	updateCaptureSessionUI()
}

func updateCaptureSessionUI() {
	s := captureSession
	if s == nil || !s.pending() {
		return
	}
	view := s.snapshot()
	captureStarting = view.phase == recordingSessionStarting
	captureStopping = view.phase == recordingSessionStopping || view.phase == recordingSessionCanceling
	captureStopRequested = view.phase == recordingSessionStopping
	if view.phase == recordingSessionRecording {
		if p, ok := view.active.(*nativeRecordingPart); ok && captureBoundPart != p {
			captureZoom, captureBoundPart = p.zoom, p
			if err := beginRecordingTools(); err != nil {
				s.mu.Lock()
				s.warning = errors.Join(s.warning, err)
				s.mu.Unlock()
				stopCapture()
				return
			}
			pumpCursorRecovery()
			startRecordingClickFeedback(p.zoom.collector.region)
		}
	} else if view.phase != recordingSessionStarting {
		retireCaptureTools()
	}
	refreshRecordingToolbar()
}

// Notifications wake the UI promptly; they are not the source of truth. A
// delayed notification must not leave a live recording locked at Starting.
// Keep the final render even after the session ends (editor handoff state).
func reconcileRecordingToolbar() {
	if captureSession != nil && captureSession.pending() {
		view := captureSession.snapshot()
		starting := view.phase == recordingSessionStarting
		stopping := view.phase == recordingSessionStopping || view.phase == recordingSessionCanceling
		stopRequested := view.phase == recordingSessionStopping
		part, native := view.active.(*nativeRecordingPart)
		needsBinding := view.phase == recordingSessionRecording && native && captureBoundPart != part
		if captureStarting != starting || captureStopping != stopping || captureStopRequested != stopRequested || needsBinding {
			updateCaptureSessionUI()
			return
		}
	}
	refreshRecordingToolbar()
}

func finishCaptureSessionUI() {
	s := captureSession
	if s == nil || s.pending() {
		return
	}
	view := s.snapshot()
	captureStarting, captureStopRequested = false, false
	// Keep hotkeys/selection gated through any warning dialog and the editor
	// ready handshake, including its nested native message pump.
	captureStopping = view.phase == recordingSessionComplete
	retireCaptureTools()
	app.mu.Lock()
	app.recording = false
	app.currentVideo = ""
	if view.phase == recordingSessionComplete {
		app.currentVideo = s.output
	}
	app.mu.Unlock()
	if closingForClickFeedback {
		captureStopping = false
		if clickFeedbackIdle() && !recordingZoomPending() {
			call(pKillTimer, hostWnd, clickCloseTimer)
			call(pDestroyWindow, hostWnd)
		}
		return
	}
	if view.phase == recordingSessionCanceled {
		captureStopping = false
		captureZoom, captureBoundPart = nil, nil
		clearOverlay()
		if view.err != nil {
			msgbox("已取消录制，部分临时文件清理失败：\n" + view.err.Error())
		}
		return
	}
	if view.phase != recordingSessionComplete {
		captureStopping = false
		clearOverlay()
		message := "录制未生成有效视频，请检查录制区域及错误日志。"
		if view.err != nil {
			message += "\n" + view.err.Error()
		}
		msgbox(message)
		return
	}
	if view.warning != nil {
		log.Printf("recording session warning: %v", view.warning)
		msgbox("视频已保留，本次录制有以下提示：\n" + view.warning.Error())
	}
	captureStopping = true
	refreshRecordingToolbar()
	if !openEditor() {
		captureStopping = false
		clearOverlay()
	}
}

func recordingZoomPending() bool {
	if captureSession != nil && captureSession.pending() {
		return true
	}
	if captureZoom == nil {
		return false
	}
	select {
	case <-captureZoom.done:
		return false
	default:
		return true
	}
}
