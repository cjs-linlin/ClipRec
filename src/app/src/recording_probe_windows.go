//go:build windows

package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

type foundationProbeConfig struct {
	Rect    PointRect
	Seconds int
}

// Set only on the isolated diagnostic build, never the normal application.
var foundationProbeOnly string

var foundationWndCallback = syscall.NewCallback(stickerWndProc)

func syscallFoundationWndProc() uintptr { return foundationWndCallback }
func syscallFoundationDwmFlush() bool {
	proc := syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmFlush")
	if proc.Find() != nil {
		return false
	}
	return int32(call(proc)) == 0
}

func foundationMarkerPixels(second bool) []byte {
	const size = 64
	pixels := make([]byte, size*size*4)
	for y := 4; y < size-4; y++ {
		for x := 4; x < size-4; x++ {
			i := (y*size + x) * 4
			pixels[i], pixels[i+1], pixels[i+2], pixels[i+3] = 60, 60, 60, 80 // Premultiplied translucent border.
			if x >= 16 && x < 48 && y >= 16 && y < 48 {
				pixels[i], pixels[i+1], pixels[i+2], pixels[i+3] = 220, 20, 240, 255
				if second {
					pixels[i], pixels[i+1], pixels[i+2] = 230, 220, 20
				}
			}
		}
	}
	return pixels
}

func foundationProbeArgs(rect PointRect, seconds int, video string) []string {
	// Diagnostic only. The production startCapture arguments remain unchanged.
	return []string{"-hide_banner", "-loglevel", "info", "-debug_ts", "-nostdin", "-n",
		"-f", "gdigrab", "-draw_mouse", "1", "-framerate", "30",
		"-offset_x", fmt.Sprint(rect.X), "-offset_y", fmt.Sprint(rect.Y),
		"-video_size", fmt.Sprintf("%dx%d", rect.W, rect.H), "-i", "desktop",
		"-t", strconv.Itoa(seconds), "-an", "-c:v", "libx264", "-preset", "ultrafast",
		"-bf", "0", "-crf", "23", "-pix_fmt", "yuv420p", "-fps_mode", "passthrough", video}
}

func readFoundationPTS(path string) (input, encoder recordingPacketPTS, inputOK, encoderOK bool, err error) {
	file, err := os.Open(path)
	if err != nil {
		return input, encoder, false, false, err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 256*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if !inputOK && strings.Contains(line, "] demuxer -> ist_index:0:0 type:video ") {
			input, inputOK = firstRecordingVideoPTS(scanner.Text(), 1000000)
			if !inputOK {
				return input, encoder, false, encoderOK, errors.New("first input packet PTS is missing or unsupported")
			}
		}
		if !encoderOK && strings.Contains(line, "[vost#0:0/") && strings.Contains(line, " encoder <- type:video ") {
			encoder, encoderOK = firstRecordingEncoderPTS(scanner.Text())
			if !encoderOK {
				return input, encoder, inputOK, false, errors.New("first encoded frame PTS is missing or unsupported")
			}
		}
	}
	return input, encoder, inputOK, encoderOK, scanner.Err()
}

func foundationProbeFrames(probe, video string) ([]float64, error) {
	cmd := exec.Command(probe, "-v", "error", "-select_streams", "v:0", "-show_frames",
		"-show_entries", "frame=best_effort_timestamp_time", "-of", "json", video)
	hideCommandWindow(cmd)
	data, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var result struct {
		Frames []struct {
			PTS string `json:"best_effort_timestamp_time"`
		}
	}
	if err = json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	frames := make([]float64, 0, len(result.Frames))
	for _, frame := range result.Frames {
		pts, err := strconv.ParseFloat(frame.PTS, 64)
		if err != nil || math.IsNaN(pts) || math.IsInf(pts, 0) {
			return nil, errors.New("invalid decoded frame PTS")
		}
		if len(frames) > 0 && pts <= frames[len(frames)-1] {
			return nil, errors.New("decoded frame PTS are not strictly increasing")
		}
		frames = append(frames, pts)
	}
	if len(frames) == 0 {
		return nil, errors.New("no decoded video frames")
	}
	return frames, nil
}

func foundationProbeGeometry(probe, video string, expected PointRect) (string, error) {
	cmd := exec.Command(probe, "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=width,height,time_base", "-of", "json", video)
	hideCommandWindow(cmd)
	data, err := cmd.Output()
	if err != nil {
		return "", err
	}
	var result struct {
		Streams []struct {
			Width, Height int
			TimeBase      string `json:"time_base"`
		}
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return "", err
	}
	if len(result.Streams) != 1 || result.Streams[0].Width != expected.W || result.Streams[0].Height != expected.H {
		return "", fmt.Errorf("recorded dimensions do not match physical rectangle: %s", data)
	}
	return result.Streams[0].TimeBase, nil
}

func foundationProbePixels(ffmpeg, video string, x, y int) ([]byte, error) {
	filter := fmt.Sprintf("crop=1:1:%d:%d:exact=1,format=rgb24", x, y)
	cmd := exec.Command(ffmpeg, "-v", "error", "-nostdin", "-i", video, "-vf", filter,
		"-fps_mode", "passthrough", "-f", "rawvideo", "pipe:1")
	hideCommandWindow(cmd)
	return cmd.Output()
}

func foundationColorIndex(pixels []byte, second bool) int {
	expected := [3]int{240, 20, 220}
	if second {
		expected = [3]int{20, 220, 230}
	}
	for i := 0; i+2 < len(pixels); i += 3 {
		match := true
		for j := 0; j < 3; j++ {
			if math.Abs(float64(int(pixels[i+j])-expected[j])) > 35 {
				match = false
			}
		}
		if match {
			return i / 3
		}
	}
	return -1
}

// This command is entered only by an explicit user-run diagnostic launcher.
// It never starts as part of normal recording, editor use, or offline tests.
func runRecordingFoundationProbe(configPath string) (resultErr error) {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	var config foundationProbeConfig
	if err = json.Unmarshal(bytes.TrimPrefix(data, []byte{239, 187, 191}), &config); err != nil {
		return err
	}
	r := config.Rect
	if r.W < 180 || r.H < 120 || r.W > 7680 || r.H > 4320 || r.W%2 != 0 || r.H%2 != 0 ||
		int64(r.X) < math.MinInt32 || int64(r.Y) < math.MinInt32 || int64(r.X)+int64(r.W) > math.MaxInt32 || int64(r.Y)+int64(r.H) > math.MaxInt32 {
		return errors.New("probe Rect must be an even physical-pixel rectangle, 180x120 through 7680x4320")
	}
	if config.Seconds < 5 || config.Seconds > 15 {
		return errors.New("probe Seconds must be 5 through 15")
	}
	root := filepath.Dir(configPath)
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	ffmpeg, probe := filepath.Join(filepath.Dir(exe), "tools", "ffmpeg.exe"), filepath.Join(filepath.Dir(exe), "tools", "ffprobe.exe")
	versionCmd := exec.Command(ffmpeg, "-version")
	hideCommandWindow(versionCmd)
	version, err := versionCmd.Output()
	if err != nil {
		return err
	}
	versionLine := strings.SplitN(string(version), "\n", 2)[0]
	if !strings.HasPrefix(versionLine, "ffmpeg version 9.0.2-") {
		return fmt.Errorf("unverified diagnostic protocol: %s", versionLine)
	}
	ff, err := os.Open(ffmpeg)
	if err != nil {
		return err
	}
	hasher := sha256.New()
	_, hashErr := io.Copy(hasher, ff)
	ff.Close()
	if hashErr != nil {
		return hashErr
	}
	prefix := filepath.Join(root, "probe-"+time.Now().Format("20060102-150405.000000000"))
	video, logPath, reportPath := prefix+".mp4", prefix+".ffmpeg.log", prefix+".report.json"
	report := map[string]any{"phase": "G3-stage2", "rectPhysicalPixels": r, "video": video,
		"ffmpegPath": ffmpeg, "ffmpegVersion": versionLine, "ffmpegSHA256": hex.EncodeToString(hasher.Sum(nil)),
		"fullManualAcceptance": false, "clockMappingValid": false, "clockMappingReason": "diagnostic not completed",
		"scope": "passive input and calibration probe; no click effects or zoom"}
	defer func() {
		if resultErr != nil {
			report["error"] = resultErr.Error()
		}
		output, e := json.MarshalIndent(report, "", "  ")
		if e == nil {
			file, e := os.OpenFile(reportPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
			if e == nil {
				_, e = file.Write(output)
				closeErr := file.Close()
				e = errors.Join(e, closeErr)
			}
			resultErr = errors.Join(resultErr, e)
		} else {
			resultErr = errors.Join(resultErr, e)
		}
		fmt.Println("Report:", reportPath)
	}()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	api := nativeRecordingInputAPI()
	restore, awareness, err := api.dpi()
	report["windowThreadDPI"] = awareness
	if err != nil {
		return err
	}
	defer restore()
	native := &nativeRecordingInput{api: api}
	observer, err := startRecordingInput(native, 256)
	if err != nil {
		return err
	}
	report["inputThreadDPI"], report["inputThreadID"] = native.awareness, observer.threadID
	defer func() {
		e := observer.Close()
		report["queueDropped"] = observer.bus.dropped.Load()
		report["inputThreadStopped"] = e == nil
		resultErr = errors.Join(resultErr, e)
	}()
	// Reuse the G1 alpha compositor; no G1 mutable recording state is touched.
	registerWndClass("ClipRecFoundationProbeV01", syscallFoundationWndProc())
	marker := PointRect{r.X + r.W/2 - 32, r.Y + r.H/2 - 32, 64, 64}
	hwnd := createWnd("ClipRecFoundationProbeV01", WS_EX_TOPMOST|WS_EX_TOOLWINDOW|WS_EX_LAYERED|WS_EX_TRANSPARENT|WS_EX_NOACTIVATE,
		WS_POPUP, marker.X, marker.Y, marker.W, marker.H, 0)
	if hwnd == 0 {
		return errors.New("cannot create diagnostic layered marker")
	}
	defer call(pDestroyWindow, hwnd)
	if err := updateStickerPixels(hwnd, marker, foundationMarkerPixels(false)); err != nil {
		return err
	}
	call(pSetWindowPos, hwnd, HWND_TOPMOST, uintptr(marker.X), uintptr(marker.Y), 64, 64, 0x0010|0x0040)
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer logFile.Close()
	signalContext, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stopSignals()
	ctx, cancel := context.WithTimeout(signalContext, time.Duration(config.Seconds+10)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, foundationProbeArgs(r, config.Seconds, video)...)
	hideCommandWindow(cmd)
	cmd.Stderr, cmd.Stdout = logFile, io.Discard
	base := time.Now()
	if err = cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var readings []time.Time
	var events []recordingInputEvent
	var toggleBefore, toggleAfter time.Time
	maxDelay := uint32(0)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	fmt.Printf("Recording physical rectangle (%d,%d) %dx%d for %ds. Click around the marker; F2 is observed only.\n", r.X, r.Y, r.W, r.H, config.Seconds)
	pumping := true
	for pumping {
		select {
		case e := <-observer.bus.events:
			if len(events) < 4096 {
				events = append(events, e)
			} else {
				report["eventLimitReached"] = true
			}
			if e.DelayMillis > maxDelay {
				maxDelay = e.DelayMillis
			}
		case err = <-done:
			pumping = false
		case now := <-ticker.C:
			readings = append(readings, time.Now())
			var msg winMSG
			for call(user32.NewProc("PeekMessageW"), uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1) != 0 {
				call(pTranslateMessage, uintptr(unsafe.Pointer(&msg)))
				call(pDispatchMessage, uintptr(unsafe.Pointer(&msg)))
			}
			if toggleBefore.IsZero() && now.Sub(base) >= 2*time.Second {
				toggleBefore = time.Now()
				if e := updateStickerPixels(hwnd, marker, foundationMarkerPixels(true)); e != nil {
					cancel()
					<-done
					return e
				}
				// Include compositor delivery in the measured transition interval.
				dwm := syscallFoundationDwmFlush()
				report["dwmFlushSucceeded"] = dwm
				toggleAfter = time.Now()
			}
		}
	}
	if err != nil {
		return fmt.Errorf("diagnostic capture failed: %w; see %s", err, logPath)
	}
	if e := observer.Close(); e != nil {
		return e
	}
	draining := true
	for draining {
		select {
		case e := <-observer.bus.events:
			if len(events) < 4096 {
				events = append(events, e)
			} else {
				report["eventLimitReached"] = true
			}
			if e.DelayMillis > maxDelay {
				maxDelay = e.DelayMillis
			}
		default:
			draining = false
		}
	}
	if err := logFile.Sync(); err != nil {
		return err
	}
	input, encoder, inputOK, encoderOK, err := readFoundationPTS(logPath)
	if err != nil {
		return err
	}
	report["firstInputPTS"], report["firstEncoderPTS"] = input, encoder
	report["inputPTSFound"], report["encoderPTSFound"] = inputOK, encoderOK
	frames, err := foundationProbeFrames(probe, video)
	if err != nil {
		return err
	}
	outputTimeBase, err := foundationProbeGeometry(probe, video, r)
	if err != nil {
		return err
	}
	report["outputTimeBase"], report["physicalDimensionsMatch"] = outputTimeBase, true
	report["firstOutputPTS"], report["outputFrames"] = frames[0], len(frames)
	clock := newRecordingClock(base, input, encoder, frames[0])
	if !inputOK || !encoderOK {
		clock.reason = "missing fixed-version first-frame evidence"
	}
	for _, reading := range readings {
		clock.sample(reading)
	}
	pixels, err := foundationProbePixels(ffmpeg, video, r.W/2, r.H/2)
	if err != nil {
		return err
	}
	first, second := foundationColorIndex(pixels, false), foundationColorIndex(pixels, true)
	layered := len(pixels) == len(frames)*3 && first >= 0 && second > first && second < len(frames)
	report["layeredMarkerCaptured"] = layered
	if !layered {
		clock.reason = "marker capture/transition could not be verified"
	}
	if toggleBefore.IsZero() || toggleAfter.IsZero() {
		clock.reason = "marker was not presented in time"
	}
	if report["dwmFlushSucceeded"] != true {
		clock.reason = "compositor presentation interval was not verified"
	}
	if observer.bus.dropped.Load() != 0 || report["eventLimitReached"] == true {
		clock.reason = "input event stream is incomplete"
	}
	if layered && clock.reason == "" {
		before, e1 := clock.seconds(recordingInputEvent{Received: toggleBefore, DelayValid: true})
		after, e2 := clock.seconds(recordingInputEvent{Received: toggleAfter, DelayValid: true})
		if e1 == nil && e2 == nil {
			actual := frames[second]
			residual := math.Max(before-actual, math.Max(actual-after, 0))
			report["markerPresentationIntervalSeconds"] = []float64{before, after}
			report["markerFirstChangedFrameSeconds"] = actual
			report["observedResidualMs"] = residual * 1000
			report["markerIntervalWidthMs"] = toggleAfter.Sub(toggleBefore).Seconds() * 1000
			report["frameQuantizationMs"] = 1000.0 / 30.0
			report["nativeTickQuantizationMs"] = 1
			report["withinOneFrameTarget"] = residual <= 1.0/30.0
			if residual > 1.0/30.0 {
				clock.reason = "observed marker/PTS alignment exceeds one 30fps frame"
			}
		} else {
			clock.reason = "marker preceded first captured frame"
		}
	}
	var samples []map[string]any
	counts := map[string]int{}
	for _, e := range events {
		counts[e.Kind]++
		if len(samples) >= 32 {
			continue
		}
		point, inside := normalizeRecordingPoint(r, e.X, e.Y)
		seconds, mappingErr := clock.seconds(e)
		entry := map[string]any{"kind": e.Kind, "systemTick": e.SystemTick, "nativeDelayMs": e.DelayMillis,
			"nativeDelayValid": e.DelayValid, "inside": inside && e.HasPoint, "injectedFlags": e.Flags}
		if e.HasPoint {
			entry["physicalPoint"] = []int32{e.X, e.Y}
			if inside {
				entry["normalized"] = point
			}
		}
		if mappingErr == nil {
			entry["videoSeconds"] = seconds
		} else {
			entry["mappingError"] = mappingErr.Error()
		}
		samples = append(samples, entry)
	}
	report["eventCounts"], report["eventSamples"], report["maxNativeDelayMs"] = counts, samples, maxDelay
	report["utcSample"], report["maxWallDriftMs"] = base.UTC(), clock.maxWallDrift.Seconds()*1000
	report["clockMappingValid"], report["clockMappingReason"] = clock.reason == "", clock.reason
	report["timingLimit"] = "Diagnostic correspondence only: DWORD input quantization, hook-chain latency and compositor/capture latency remain. Mixed-DPI and G1 coexistence require human validation."
	return nil
}
