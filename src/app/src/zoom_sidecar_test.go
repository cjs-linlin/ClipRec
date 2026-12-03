package main

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func zoomTestSidecar(t *testing.T) (string, ZoomSidecar) {
	t.Helper()
	video := filepath.Join(t.TempDir(), "recording.mp4")
	if err := os.WriteFile(video, []byte("video-byte-sentinel"), 0600); err != nil {
		t.Fatal(err)
	}
	stat, err := os.Stat(video)
	if err != nil {
		t.Fatal(err)
	}
	doc := ZoomSidecar{Version: ZoomSidecarVersion, Spec: DefaultZoomSpec(), State: "complete", ClockTrusted: true,
		Source: ZoomSource{Name: filepath.Base(video), Bytes: stat.Size(), ModTimeNanos: stat.ModTime().UnixNano(), Width: 640, Height: 360, Duration: 2},
		Events: []ZoomEvent{{Kind: "down", Time: .2, X: .8, Y: .2}, {Kind: "up", Time: 1}}}
	return video, doc
}

func TestZoomSidecarRetainsLegacyOnePointFiveScale(t *testing.T) {
	video, doc := zoomTestSidecar(t)
	doc.Spec.Scale = 1.5
	if err := WriteZoomSidecar(video, doc); err != nil {
		t.Fatal(err)
	}
	program, warning := ReadZoomSidecar(video, doc.Source)
	if warning != "" || program.Spec.Scale != 1.5 {
		t.Fatalf("old recording policy changed: %s", warning)
	}
	requireZoomAffine(t, EvaluateZoom(program, .6), ZoomAffine{S: 1.5, TX: -.4, TY: -.1})
}

func TestZoomSidecarRoundtripMissingAndSourceIdentity(t *testing.T) {
	video, doc := zoomTestSidecar(t)
	program, warning := ReadZoomSidecar(video, doc.Source)
	if warning != "" || len(program.Phases) != 0 {
		t.Fatal("missing sidecar is not normal legacy behavior")
	}
	if err := WriteZoomSidecar(video, doc); err != nil {
		t.Fatal(err)
	}
	program, warning = ReadZoomSidecar(video, doc.Source)
	if warning != "" || program.Width != 640 {
		t.Fatalf("roundtrip: %+v %s", program, warning)
	}
	requireZoomAffine(t, EvaluateZoom(program, .6), ZoomAffine{S: 2, TX: -.8, TY: -.2})
	for _, field := range []string{"name", "bytes", "modtime", "width", "height", "duration", "firstpts"} {
		expected := doc.Source
		switch field {
		case "name":
			expected.Name = "other.mp4"
		case "bytes":
			expected.Bytes++
		case "modtime":
			expected.ModTimeNanos++
		case "width":
			expected.Width++
		case "height":
			expected.Height++
		case "duration":
			expected.Duration++
		case "firstpts":
			expected.FirstPTS = .1
		}
		p, w := ReadZoomSidecar(video, expected)
		if w == "" || len(p.Phases) != 0 {
			t.Fatalf("accepted source mismatch %s", field)
		}
	}
	// A complete production probe with FirstPTS=0 must check a nonzero saved PTS.
	doc.Source.FirstPTS = .1
	if err := WriteZoomSidecar(video, doc); err != nil {
		t.Fatal(err)
	}
	expected := doc.Source
	expected.FirstPTS = 0
	if _, warning := ReadZoomSidecar(video, expected); warning == "" {
		t.Fatal("zero first PTS was treated as unspecified for full metadata")
	}
	doc.Source.FirstPTS = 0
	if err := WriteZoomSidecar(video, doc); err != nil {
		t.Fatal(err)
	}
	if _, warning := ReadZoomSidecar(video, ZoomSource{Width: 640}); warning != "" {
		t.Fatal("partial metadata fixture should remain usable:", warning)
	}
}

func TestZoomSidecarRequiresZeroPresentationOrigin(t *testing.T) {
	video, doc := zoomTestSidecar(t)
	for _, state := range []string{"complete", "interrupted"} {
		for _, first := range []float64{.04, -.04, doc.Spec.Epsilon * 2} {
			doc.State, doc.Source.FirstPTS = state, first
			if err := WriteZoomSidecar(video, doc); err != nil {
				t.Fatal("finite diagnostic PTS must remain persistable:", err)
			}
			program, warning := ReadZoomSidecar(video, doc.Source)
			if len(program.Phases) != 0 || !strings.Contains(warning, "首帧时间戳未归零") {
				t.Fatalf("nonzero origin accepted: state=%s pts=%g warning=%s", state, first, warning)
			}
		}
	}
	doc.State, doc.Source.FirstPTS = "complete", 0
	if err := WriteZoomSidecar(video, doc); err != nil {
		t.Fatal(err)
	}
	expected := doc.Source
	expected.FirstPTS = doc.Spec.Epsilon * 2
	if program, warning := ReadZoomSidecar(video, expected); len(program.Phases) != 0 || !strings.Contains(warning, "首帧时间戳未归零") {
		t.Fatal("complete probe's nonzero origin was ignored")
	}
	for _, first := range []float64{0, doc.Spec.Epsilon, -doc.Spec.Epsilon} {
		doc.Source.FirstPTS = first
		if err := WriteZoomSidecar(video, doc); err != nil {
			t.Fatal(err)
		}
		if program, warning := ReadZoomSidecar(video, doc.Source); len(program.Phases) == 0 || warning != "" {
			t.Fatalf("zero-tolerance boundary rejected: pts=%g warning=%s", first, warning)
		}
	}
	doc.State, doc.ClockTrusted, doc.Source.FirstPTS = "disabled", false, -.04
	if err := WriteZoomSidecar(video, doc); err != nil {
		t.Fatal("disabled diagnostics discarded real PTS:", err)
	}
	stored, err := os.ReadFile(ZoomSidecarPath(video))
	if err != nil || !strings.Contains(string(stored), `"firstPTS": -0.04`) {
		t.Fatal("disabled diagnostics lost PTS metadata")
	}
}

func TestZoomSidecarCheckpointDisabledAndInterrupted(t *testing.T) {
	video, doc := zoomTestSidecar(t)
	for _, state := range []string{"recording", "disabled"} {
		checkpoint := doc
		checkpoint.State, checkpoint.ClockTrusted, checkpoint.Warning = state, false, "checkpoint without final probe"
		checkpoint.Source.Bytes, checkpoint.Source.ModTimeNanos, checkpoint.Source.Duration = 0, 0, 0
		if err := WriteZoomSidecar(video, checkpoint); err != nil {
			t.Fatal(err)
		}
		program, warning := ReadZoomSidecar(video, ZoomSource{})
		if warning == "" || len(program.Phases) != 0 {
			t.Fatalf("checkpoint became trusted: %s", state)
		}
	}
	doc.State, doc.Warning = "interrupted", "recording interrupted; trusted final probe available"
	if err := WriteZoomSidecar(video, doc); err != nil {
		t.Fatal(err)
	}
	program, warning := ReadZoomSidecar(video, doc.Source)
	if warning != doc.Warning || len(program.Phases) == 0 {
		t.Fatal("trusted interrupted recording cannot be recovered")
	}
	doc.ClockTrusted = false
	if err := WriteZoomSidecar(video, doc); err != nil {
		t.Fatal(err)
	}
	if program, warning = ReadZoomSidecar(video, doc.Source); warning == "" || len(program.Phases) != 0 {
		t.Fatal("untrusted final clock was accepted")
	}
}

func TestZoomSidecarAtomicReplaceFailurePreservesBytes(t *testing.T) {
	video, doc := zoomTestSidecar(t)
	if err := WriteZoomSidecar(video, doc); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(ZoomSidecarPath(video))
	doc.Warning = "new warning"
	called := false
	err := writeZoomSidecar(video, doc, func(temporary, final string) error {
		called = true
		if filepath.Dir(temporary) != filepath.Dir(video) || final != ZoomSidecarPath(video) {
			t.Fatal("sidecar moved to another directory")
		}
		if _, err := os.ReadFile(temporary); err != nil {
			t.Fatal("temporary snapshot was not closed and readable")
		}
		return errors.New("injected replace failure")
	})
	if err == nil || !called {
		t.Fatal("injected replace failure was hidden")
	}
	after, _ := os.ReadFile(ZoomSidecarPath(video))
	videoBytes, _ := os.ReadFile(video)
	if string(before) != string(after) || string(videoBytes) != "video-byte-sentinel" {
		t.Fatal("failed replacement modified previous sidecar or source video")
	}
	files, _ := os.ReadDir(filepath.Dir(video))
	if len(files) != 2 {
		t.Fatalf("temporary file leaked: %v", files)
	}
	if err := WriteZoomSidecar(video, doc); err != nil {
		t.Fatal("replacement of existing sidecar failed:", err)
	}
	_, warning := ReadZoomSidecar(video, doc.Source)
	if warning != doc.Warning {
		t.Fatal("replacement was not published")
	}
}

func TestZoomSidecarRejectsCorruptAndOversizedFiles(t *testing.T) {
	video, doc := zoomTestSidecar(t)
	valid, _ := json.Marshal(doc)
	for _, data := range [][]byte{[]byte("{"), append(append([]byte{}, valid...), []byte(" {}")...),
		[]byte(strings.Replace(string(valid), `"version":1`, `"version":99`, 1)),
		[]byte(strings.Replace(string(valid), `"state":"complete"`, `"state":"unknown"`, 1)),
		[]byte(strings.Replace(string(valid), `"time":0.2`, `"time":3`, 1)),
		[]byte(strings.Replace(string(valid), `"firstPTS":0`, `"firstPTS":1e999`, 1)),
		[]byte(strings.TrimSuffix(string(valid), "}") + `,"unknown":true}`),
	} {
		if err := os.WriteFile(ZoomSidecarPath(video), data, 0600); err != nil {
			t.Fatal(err)
		}
		if p, warning := ReadZoomSidecar(video, doc.Source); warning == "" || len(p.Phases) != 0 {
			t.Fatalf("corrupt file accepted: %s", data)
		}
	}
	if err := os.WriteFile(ZoomSidecarPath(video), make([]byte, DefaultZoomSpec().MaxSidecarBytes+1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, warning := ReadZoomSidecar(video, doc.Source); warning == "" {
		t.Fatal("oversized file accepted")
	}
	doc.Events[0].Time = math.NaN()
	if err := WriteZoomSidecar(video, doc); err == nil {
		t.Fatal("nonfinite event was persisted")
	}
}
