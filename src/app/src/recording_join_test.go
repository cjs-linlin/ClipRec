package main

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func recordingJoinTestDir(t *testing.T) string {
	t.Helper()
	root := filepath.Join("..", "..", "..", "tests", ".cache", "g4b-20261202")
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(root, strings.ReplaceAll(t.Name(), "/", "-")+"-")
	if err != nil {
		t.Fatal(err)
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestRecordingJoinVideoDurationUsesStreamTicks(t *testing.T) {
	duration, err := recordingVideoDuration("11011", "1/30000", ".567")
	if err != nil || math.Abs(duration-11011.0/30000) > 1e-12 {
		t.Fatalf("video track duration: %g %v", duration, err)
	}
	if duration, err = recordingVideoDuration("", "", ".033366667"); err != nil || duration <= 0 || duration >= .08 {
		t.Fatalf("single-frame segments must not inherit editor's 80ms minimum: %g %v", duration, err)
	}
	for _, s := range []string{"0", "-1", "NaN", "Inf", "N/A"} {
		if _, err = recordingVideoDuration("", "", s); !errors.Is(err, errRecordingPartEmpty) {
			t.Fatalf("empty duration %s: %v", s, err)
		}
	}
}

func TestRecordingJoinGraphUsesBoundedPairedConcat(t *testing.T) {
	parts := []recordingJoinPart{{source: ZoomSource{FirstPTS: .1}, duration: .367033333, audio: true}, {duration: .233566667}, {duration: .433766667, audio: true}}
	graph, audio, duration := recordingJoinGraph(parts)
	if !audio || math.Abs(duration-1.034366667) > 1e-12 {
		t.Fatalf("join metadata: %t %g", audio, duration)
	}
	for _, fragment := range []string{"concat=n=3:v=1:a=1", "asetpts=PTS-(" + zoomExportNumber(.1) + ")/TB", "first_pts=0", "anullsrc=r=48000:cl=stereo", "atrim=end_sample=17618", "atrim=end_sample=11211"} {
		if !strings.Contains(graph, fragment) {
			t.Fatalf("missing %s in %s", fragment, graph)
		}
	}
	for _, rejected := range []string{"interleave", "scale=", "crop=", "fps=", "STARTPTS/TB"} {
		if strings.Contains(graph, rejected) {
			t.Fatalf("unexpected %s in %s", rejected, graph)
		}
	}
	graph, audio, _ = recordingJoinGraph([]recordingJoinPart{{duration: .033366667}, {duration: .033366667}})
	if audio || !strings.Contains(graph, "anullsink") || !strings.Contains(graph, "concat=n=2:v=1:a=1") {
		t.Fatalf("video-only still needs a duration clock: %s", graph)
	}
}

func recordingJoinSidecarFixture(t *testing.T, dir, name string, duration float64, events []ZoomEvent) recordingJoinPart {
	t.Helper()
	video := filepath.Join(dir, name+".mp4")
	if err := os.WriteFile(video, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(video)
	if err != nil {
		t.Fatal(err)
	}
	source := ZoomSource{Name: filepath.Base(video), Bytes: st.Size(), ModTimeNanos: st.ModTime().UnixNano(), Width: 180, Height: 120, Duration: duration + .2}
	doc := ZoomSidecar{Version: ZoomSidecarVersion, Spec: DefaultZoomSpec(), Source: source, State: "complete", ClockTrusted: true, Events: events}
	if err = WriteZoomSidecar(video, doc); err != nil {
		t.Fatal(err)
	}
	return recordingJoinPart{video: video, source: source, duration: duration}
}

func TestRecordingJoinSidecarOffsetsUseVideoLengthAndCloseHeld(t *testing.T) {
	dir := recordingJoinTestDir(t)
	first := recordingJoinSidecarFixture(t, dir, "a", 11.0*1001/30000, []ZoomEvent{{Kind: "down", Time: .04, X: .25, Y: .5}, {Kind: "up", Time: .5}})
	second := recordingJoinSidecarFixture(t, dir, "b", 7.0*1001/30000, []ZoomEvent{{Kind: "down", Time: .04, X: .75, Y: .5}, {Kind: "up", Time: .14}})
	source := second.source
	source.Name, source.Duration = "final.mp4", first.duration+second.duration
	doc := recordingJoinedSidecar([]recordingJoinPart{first, second}, source)
	if !doc.ClockTrusted || doc.State != "complete" || len(doc.Events) != 4 {
		t.Fatalf("sidecar: %+v", doc)
	}
	if doc.Events[1].Kind != "cancel" || doc.Events[1].Time != first.duration || math.Abs(doc.Events[2].Time-(first.duration+.04)) > 1e-12 {
		t.Fatalf("video length, rather than audio/container tail, must govern offsets: %+v", doc.Events)
	}
	if _, err := CompileZoomWithSpec(doc.Events, doc.Spec, source.Width, source.Height, source.Duration); err != nil {
		t.Fatal(err)
	}
	second.source.Bytes++
	doc = recordingJoinedSidecar([]recordingJoinPart{first, second}, source)
	if doc.ClockTrusted || doc.State != "disabled" || doc.Warning == "" || len(doc.Events) != 0 {
		t.Fatalf("invalid identity must retain video with an explicit disabled sidecar: %+v", doc)
	}
}

func TestRecordingJoinCancelledBeforeWorkCreatesNothing(t *testing.T) {
	dir := recordingJoinTestDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	output := filepath.Join(dir, "output.mp4")
	if err := joinRecordingPartsContext(ctx, "", "", []string{"unused"}, output); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("cancelled join created output: %v", err)
	}
}

func TestRecordingJoinReservationRejectsPopulatedFiles(t *testing.T) {
	dir := recordingJoinTestDir(t)
	output := filepath.Join(dir, "reserved.mp4")
	if err := os.WriteFile(output, []byte("existing recording"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ZoomSidecarPath(output), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := joinReservedRecordingPartsContext(context.Background(), "", "", []string{"unused"}, output); err == nil {
		t.Fatal("reserved join accepted a nonempty output")
	}
	data, err := os.ReadFile(output)
	if err != nil || string(data) != "existing recording" {
		t.Fatalf("existing recording changed: %q %v", data, err)
	}
	if err = joinRecordingPartsContext(context.Background(), "", "", []string{"unused"}, output); err == nil {
		t.Fatal("ordinary join accepted a preexisting output")
	}
}

func TestRecordingJoinCachedSingleAdoptsOwnedFileWithoutMediaProcess(t *testing.T) {
	dir := recordingJoinTestDir(t)
	p := recordingJoinSidecarFixture(t, dir, "single", 1, []ZoomEvent{{Kind: "down", Time: .1, X: .4, Y: .6}, {Kind: "up", Time: .7}})
	input, err := os.Open(p.video)
	if err != nil {
		t.Fatal(err)
	}
	// File.Stat eagerly records the Windows file ID. Path-based os.Stat can
	// defer that lookup until after the old path has already been renamed.
	before, err := input.Stat()
	_ = input.Close()
	if err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "final.mp4")
	if _, err = reserveRecordingJoinOutput(output, false); err != nil {
		t.Fatal(err)
	}
	// The synthetic bytes are deliberately not a media file and neither
	// executable exists: this path must only rename and bind the event identity.
	if err = joinReservedRecordingPartsCachedContext(context.Background(), "missing-ffmpeg", "missing-ffprobe", []recordingJoinPart{p}, output); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(output)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("single segment was copied instead of renamed: %v", err)
	}
	if _, err = os.Stat(p.video); !os.IsNotExist(err) {
		t.Fatalf("owned source was not adopted: %v", err)
	}
	final := p.source
	final.Name = filepath.Base(output)
	program, warning := ReadZoomSidecar(output, final)
	if warning != "" || EvaluateZoom(program, .3).S <= 1 {
		t.Fatalf("event identity not rebound: %s", warning)
	}
}

func TestRecordingJoinCachedRejectsStaleOrUnownedMetadata(t *testing.T) {
	for _, change := range []string{"bytes", "mtime", "name", "duration", "populated-output", "canceled"} {
		t.Run(change, func(t *testing.T) {
			dir := recordingJoinTestDir(t)
			p := recordingJoinSidecarFixture(t, dir, "part", 1, nil)
			output := filepath.Join(dir, "final.mp4")
			if _, err := reserveRecordingJoinOutput(output, false); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch change {
			case "bytes":
				p.source.Bytes++
			case "mtime":
				p.source.ModTimeNanos++
			case "name":
				p.source.Name = "other.mp4"
			case "duration":
				p.duration = math.NaN()
			case "populated-output":
				if err := os.WriteFile(output, []byte("personal"), 0600); err != nil {
					t.Fatal(err)
				}
			case "canceled":
				cancel()
			}
			if err := joinReservedRecordingPartsCachedContext(ctx, "", "", []recordingJoinPart{p}, output); err == nil {
				t.Fatal("unsafe cached input accepted")
			}
			data, err := os.ReadFile(p.video)
			if err != nil || string(data) != "fixture" {
				t.Fatalf("invalid metadata removed source: %v", err)
			}
			if change == "populated-output" {
				data, err = os.ReadFile(output)
				if err != nil || string(data) != "personal" {
					t.Fatal("cached adoption overwrote an existing recording")
				}
			}
		})
	}
}
