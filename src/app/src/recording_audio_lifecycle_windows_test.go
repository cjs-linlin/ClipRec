//go:build windows

package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// An offline child process stands in for the video encoder. It touches no
// desktop, camera or audio endpoint and exits through the real q stdin path.
func TestRecordingAudioProcessHelper(t *testing.T) {
	mode := os.Getenv("CLIPREC_AUDIO_HELPER_MODE")
	if mode == "" {
		return
	}
	if ready := os.Getenv("CLIPREC_AUDIO_HELPER_READY"); ready != "" {
		if err := os.WriteFile(ready, []byte("ready"), 0600); err != nil {
			os.Exit(2)
		}
	}
	if mode == "block" {
		time.Sleep(time.Hour)
		os.Exit(3)
	}
	s := bufio.NewScanner(os.Stdin)
	for s.Scan() {
		if s.Text() == "q" {
			if release := os.Getenv("CLIPREC_AUDIO_HELPER_Q_RELEASE"); release != "" {
				if err := os.WriteFile(os.Getenv("CLIPREC_AUDIO_HELPER_Q_READY"), []byte("waiting for release"), 0600); err != nil {
					os.Exit(5)
				}
				deadline := time.Now().Add(10 * time.Second)
				for {
					if _, err := os.Stat(release); err == nil {
						break
					}
					if time.Now().After(deadline) {
						os.Exit(6)
					}
					time.Sleep(5 * time.Millisecond)
				}
			}
			os.Exit(0)
		}
	}
	os.Exit(4)
}

func TestRecordingAudioFailureStopsPeerBeforeSlowVideoExit(t *testing.T) {
	p := audioTestPart(t)
	gateDir := t.TempDir()
	release, ready := filepath.Join(gateDir, "release"), filepath.Join(gateDir, "q-ready")
	t.Setenv("CLIPREC_AUDIO_HELPER_Q_RELEASE", release)
	t.Setenv("CLIPREC_AUDIO_HELPER_Q_READY", ready)
	fail := make(chan struct{})
	p.startAudio = func(ctx context.Context, path string) (*recordingAudioCapture, error) {
		return audioTestSignalFailure(ctx, path, fail)
	}
	p.defaultMicrophone = true
	p.startMicrophone = audioTestFakeOwner
	if err := p.start(); err != nil {
		_ = p.finish(time.Now(), true)
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- p.wait() }()
	waited := false
	defer func() {
		p.cancel()
		if !waited {
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Error("canceled helper did not retire")
			}
		}
		_ = p.finish(time.Now(), true)
	}()
	close(fail)
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("video never reached its q exit gate")
		}
		time.Sleep(5 * time.Millisecond)
	}
	select {
	case <-p.microphone.stop:
	case <-time.After(2 * time.Second):
		t.Fatal("failed source did not stop peer while video exit gate remained closed")
	}
	if _, err := os.Stat(release); !os.IsNotExist(err) {
		t.Fatal("video exit gate released before peer stop")
	}
	select {
	case err := <-done:
		waited = true
		t.Fatalf("wait bypassed delayed video exit: %v", err)
	default:
	}
	if err := os.WriteFile(release, []byte("release"), 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		waited = true
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("delayed video did not retire")
	}
}

func audioTestPart(t *testing.T) *nativeRecordingPart {
	t.Helper()
	t.Setenv("CLIPREC_AUDIO_HELPER_MODE", "stdin")
	p, err := newNativeRecordingPart(os.Args[0], "unused-probe", filepath.Join(t.TempDir(), "video.mp4"), PointRect{W: 180, H: 120}, []string{"-test.run=^TestRecordingAudioProcessHelper$"}, true)
	if err != nil {
		t.Fatal(err)
	}
	return p.(*nativeRecordingPart)
}

func audioTestFakeOwner(ctx context.Context, path string) (*recordingAudioCapture, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	a := &recordingAudioCapture{path: path, done: make(chan struct{}), stop: make(chan struct{}), owned: err == nil}
	if err != nil {
		a.err = err
		close(a.done)
		return a, err
	}
	if _, err = file.Write([]byte("recoverable raw")); err != nil {
		file.Close()
		a.err = err
		close(a.done)
		return a, err
	}
	file.Close()
	go func() {
		select {
		case <-ctx.Done():
			a.err = ctx.Err()
		case <-a.stop:
		}
		close(a.done)
	}()
	return a, nil
}

func TestRecordingAudioFakeOwnerStopAndCancel(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		t.Run(map[bool]string{true: "cancel", false: "stop"}[cancel], func(t *testing.T) {
			p := audioTestPart(t)
			p.startAudio = audioTestFakeOwner
			p.defaultMicrophone = true
			p.startMicrophone = audioTestFakeOwner
			if err := p.start(); err != nil {
				t.Fatal(err)
			}
			if cancel {
				p.cancel()
				p.cancel()
			} else {
				p.stop()
				p.stop()
			}
			done := make(chan error, 1)
			go func() { done <- p.wait() }()
			select {
			case err := <-done:
				if err != nil && !cancel {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				p.cancel()
				t.Fatal("video/audio owners did not exit")
			}
			select {
			case <-p.audio.done:
			default:
				t.Fatal("wait returned before audio owner")
			}
			_ = p.finish(time.Now(), true)
			if _, err := os.Stat(p.audio.path); !os.IsNotExist(err) {
				t.Fatal("canceled raw not cleaned", err)
			}
			if _, err := os.Stat(p.microphone.path); !os.IsNotExist(err) {
				t.Fatal("microphone cancel raw not cleaned", err)
			}
		})
	}
}

func TestRecordingAudioEarlyCancelAndCollision(t *testing.T) {
	p := audioTestPart(t)
	p.cancel()
	p.startAudio = func(ctx context.Context, path string) (*recordingAudioCapture, error) {
		if ctx.Err() == nil {
			t.Fatal("early cancel lost")
		}
		return nil, ctx.Err()
	}
	if err := p.start(); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	_ = p.finish(time.Now(), true)
	p = audioTestPart(t)
	p.startAudio = audioTestFakeOwner
	path := p.video + ".system.raw"
	if err := os.WriteFile(path, []byte("personal"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := p.start(); err == nil {
		t.Fatal("collision accepted")
	}
	_ = p.finish(time.Now(), true)
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "personal" {
		t.Fatal("collision damaged personal raw")
	}
}

func TestRecordingAudioFailureStopsVideoPromptly(t *testing.T) {
	p := audioTestPart(t)
	fail := make(chan struct{})
	p.startAudio = func(ctx context.Context, path string) (*recordingAudioCapture, error) {
		return audioTestSignalFailure(ctx, path, fail)
	}
	if err := p.start(); err != nil {
		t.Fatal(err)
	}
	close(fail)
	done := make(chan error, 1)
	go func() { done <- p.wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		p.cancel()
		t.Fatal("failed audio left video recording")
	}
	if p.audio.err == nil {
		t.Fatal("audio failure lost")
	}
	_ = p.finish(time.Now(), true)
}

func TestRecordingAudioMuxRunningChildCanceledAndWaited(t *testing.T) {
	t.Setenv("CLIPREC_AUDIO_HELPER_MODE", "block")
	ready := filepath.Join(t.TempDir(), "ready")
	t.Setenv("CLIPREC_AUDIO_HELPER_READY", ready)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- runRecordingAudioCommand(ctx, os.Args[0], "-test.run=^TestRecordingAudioProcessHelper$")
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("helper did not start")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("mux child was not killed and waited")
	}
}

func audioSessionWaitPhase(t *testing.T, s *recordingSession, phase recordingSessionPhase) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for s.snapshot().phase != phase {
		if time.Now().After(deadline) {
			t.Fatalf("session phase %+v, expected %v", s.snapshot(), phase)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func audioFailedMuxSession(t *testing.T, configure ...func(*recordingSessionOps)) (*recordingSession, <-chan *nativeRecordingPart) {
	t.Helper()
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	dir := t.TempDir()
	output := filepath.Join(dir, "out.mp4")
	if err := reserveRecordingFiles(output); err != nil {
		t.Fatal(err)
	}
	created := make(chan *nativeRecordingPart, 4)
	ops := recordingSessionOps{
		part: func(path string) (recordingSessionPart, error) {
			graph := fmt.Sprintf("testsrc2=s=180x120:r=30:d=1,settb=AVTB,setpts=PTS+%d/TB", time.Now().Unix())
			part, err := newNativeRecordingPart(ff, probe, path, PointRect{W: 180, H: 120}, []string{"-hide_banner", "-loglevel", "info", "-debug_ts", "-y", "-re", "-f", "lavfi", "-i", graph, "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p"}, true)
			if err != nil {
				return nil, err
			}
			p := part.(*nativeRecordingPart)
			p.defaultMicrophone = true
			p.startAudio = func(ctx context.Context, path string) (*recordingAudioCapture, error) {
				a, err := audioTestFakeOwner(ctx, path)
				if err != nil {
					return a, err
				}
				a.format = recordingAudioFormat{Rate: 48000, Channels: 2, ContainerBits: 32, ValidBits: 32, BlockAlign: 8, Float: true, ChannelMask: 3}
				a.anchor = recordingAudioAnchor{at: time.Now()}
				if err = os.WriteFile(path, make([]byte, 48000*8), 0600); err != nil {
					return a, err
				}
				return a, nil
			}
			p.startMicrophone = func(ctx context.Context, path string) (*recordingAudioCapture, error) {
				a, err := audioTestFakeOwner(ctx, path)
				if err != nil {
					return a, err
				}
				a.format = recordingAudioFormat{Rate: 44100, Channels: 1, ContainerBits: 16, ValidBits: 16, BlockAlign: 2}
				a.anchor = recordingAudioAnchor{at: time.Now()}
				return a, os.WriteFile(path, make([]byte, 44100*2), 0600)
			}
			p.ff = filepath.Join(dir, "missing-mux.exe")
			created <- p
			return p, nil
		}, join: func(ctx context.Context, parts []string, output string) error {
			return joinReservedRecordingPartsContext(ctx, ff, probe, parts, output)
		},
	}
	for _, apply := range configure {
		apply(&ops)
	}
	s := newRecordingSession(output, ops)
	go s.run()
	return s, created
}

func TestRecordingAudioSessionMuxFailureRetainsRecoverableParts(t *testing.T) {
	for _, resume := range []bool{false, true} {
		t.Run(map[bool]string{false: "stop", true: "pause-continue-stop"}[resume], func(t *testing.T) {
			s, created := audioFailedMuxSession(t)
			first := <-created
			audioSessionWaitPhase(t, s, recordingSessionRecording)
			if resume {
				time.Sleep(250 * time.Millisecond)
				if !s.pause() {
					t.Fatal("pause rejected")
				}
				audioSessionWaitPhase(t, s, recordingSessionPaused)
				if !s.pause() {
					t.Fatal("resume rejected")
				}
				<-created
			}
			select {
			case <-s.done:
			case <-time.After(8 * time.Second):
				s.cancel()
				t.Fatal("session did not finish")
			}
			view := s.snapshot()
			if view.phase != recordingSessionComplete || view.warning == nil {
				t.Fatalf("mux failure was silently lost %+v", view)
			}
			for _, path := range []string{first.video, ZoomSidecarPath(first.video), first.video + ".system.raw", first.video + ".system.raw.json", first.video + ".microphone.raw", first.video + ".microphone.raw.json", s.output} {
				if _, err := os.Stat(path); err != nil {
					t.Fatal("recovery resource was removed", path, err)
				}
			}
			b, err := os.ReadFile(first.video + ".system.raw.json")
			if err != nil || !bytes.Contains(b, []byte(`"VideoFirstUTCNano":`)) || !bytes.Contains(b, []byte(`"Rate":48000`)) {
				t.Fatalf("recovery format/anchor missing: %s %v", b, err)
			}
		})
	}
}

func TestRecordingAudioSessionCancelRetiredFailedMuxOwner(t *testing.T) {
	s, created := audioFailedMuxSession(t)
	part := <-created
	audioSessionWaitPhase(t, s, recordingSessionRecording)
	time.Sleep(250 * time.Millisecond)
	if !s.pause() {
		t.Fatal("pause rejected")
	}
	audioSessionWaitPhase(t, s, recordingSessionPaused)
	if _, err := os.Stat(part.video + ".system.raw.json"); err != nil {
		t.Fatal("failed mux fixture did not retain recovery metadata", err)
	}
	if !s.cancel() {
		t.Fatal("cancel rejected")
	}
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
		t.Fatal("cancel did not retire")
	}
	if s.snapshot().phase != recordingSessionCanceled {
		t.Fatal(s.snapshot())
	}
	for _, path := range []string{part.video, ZoomSidecarPath(part.video), part.video + ".system.raw", part.video + ".system.raw.json", part.video + ".microphone.raw", part.video + ".microphone.raw.json", s.output, ZoomSidecarPath(s.output)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("retired cancel leaked owned resource", path, err)
		}
	}
}

func TestRecordingAudioSessionCancelDuringJoinWaitsForRetiredCleanup(t *testing.T) {
	joining, cleaning, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	s, created := audioFailedMuxSession(t, func(ops *recordingSessionOps) {
		ops.join = func(ctx context.Context, _ []string, _ string) error { close(joining); <-ctx.Done(); return ctx.Err() }
		ops.remove = func(path string) error { once.Do(func() { close(cleaning); <-release }); return os.Remove(path) }
	})
	part := <-created
	select {
	case <-joining:
	case <-time.After(8 * time.Second):
		s.cancel()
		close(release)
		t.Fatal("session did not enter join")
	}
	if !s.cancel() {
		close(release)
		t.Fatal("cancel rejected")
	}
	select {
	case <-cleaning:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("canceled cleanup did not start")
	}
	if !s.pending() {
		close(release)
		t.Fatal("cancel completed before cleanup barrier")
	}
	for _, path := range []string{part.video + ".system.raw", part.video + ".system.raw.json", part.video + ".microphone.raw", part.video + ".microphone.raw.json"} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			close(release)
			t.Fatal("retired owner was not cleaned before video cleanup", err)
		}
	}
	close(release)
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
		t.Fatal("cancel cleanup did not retire")
	}
	if s.snapshot().phase != recordingSessionCanceled {
		t.Fatal(s.snapshot())
	}
}

func TestRecordingAudioSecondOwnerFailureAndMicrophoneFailure(t *testing.T) {
	for _, failStart := range []bool{true, false} {
		t.Run(fmt.Sprint("start-failure-", failStart), func(t *testing.T) {
			p := audioTestPart(t)
			p.defaultMicrophone = true
			p.startAudio = audioTestFakeOwner
			fail := make(chan struct{})
			p.startMicrophone = func(ctx context.Context, path string) (*recordingAudioCapture, error) {
				if !failStart {
					return audioTestSignalFailure(ctx, path, fail)
				}
				a, err := audioTestFakeOwner(ctx, path)
				if err != nil {
					return a, err
				}
				a.requestStop()
				<-a.done
				a.err = errors.New("simulated microphone failure")
				if failStart {
					return a, a.err
				}
				return a, nil
			}
			err := p.start()
			if failStart {
				if err == nil || p.started {
					t.Fatal("video started despite microphone failure")
				}
				select {
				case <-p.audio.done:
				default:
					t.Fatal("first owner still active after second failed")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				close(fail)
				done := make(chan error, 1)
				go func() { done <- p.wait() }()
				select {
				case err = <-done:
					if err != nil {
						t.Fatal(err)
					}
				case <-time.After(5 * time.Second):
					p.cancel()
					t.Fatal("mic failure did not stop video")
				}
			}
			_ = p.finish(time.Now(), true)
			for _, a := range p.audioSources() {
				if _, err = os.Stat(a.path); !os.IsNotExist(err) {
					t.Fatal("dual failure cleanup left raw", err)
				}
			}
		})
	}
}

func audioTestSignalFailure(ctx context.Context, path string, fail <-chan struct{}) (*recordingAudioCapture, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	a := &recordingAudioCapture{path: path, done: make(chan struct{}), stop: make(chan struct{}), owned: true}
	go func() {
		select {
		case <-fail:
			a.err = errors.New("simulated audio device/write failure")
		case <-ctx.Done():
			a.err = ctx.Err()
		case <-a.stop:
		}
		close(a.done)
	}()
	return a, nil
}
