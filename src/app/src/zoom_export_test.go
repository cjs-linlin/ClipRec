package main

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestZoomExportGraphSourceTimeAndLegacy(t *testing.T) {
	program := mustCompileZoom(t, []ZoomEvent{{Kind: "down", Time: .1, X: .99, Y: .99}, {Kind: "up", Time: .4}}, 2)
	graph, err := buildExportFilterGraph([]Segment{{.3, .7}, {1.1, 1.7}}, 1.5, 720, 24, true, &CropRect{X: .1, Y: .1, W: .8, H: .8}, &program)
	if err != nil {
		t.Fatal(err)
	}
	trim, zoom, timebase := strings.Index(graph, "trim=start=0.29999999999999999:end=1.7"), strings.Index(graph, "scale=w="), strings.Index(graph, "settb=1/10000000")
	if trim < 0 || zoom <= trim || timebase <= zoom || !strings.Contains(graph, "t-(0.40000000000000002)") || strings.Contains(graph, "iw-ow") && strings.Index(graph, "iw-ow") < timebase {
		t.Fatalf("zoom rebased a source cut or used dynamic crop context: %s", graph)
	}
	if !strings.Contains(graph, ":exact=1,setsar=1,settb=1/10000000,setpts='if(eq(N,0),0,") || strings.Count(graph, "atempo=") != 1 || !strings.Contains(graph, "apad=pad_dur=0.25,atempo=1.5,apad,atrim=duration=") || strings.Contains(graph, "interleave") || strings.Contains(graph, ":v=1:a=0") || strings.Count(graph, "[0:v]") != 1 {
		t.Fatal("unexpected geometry/time/audio order")
	}
	legacy, err := buildExportFilterGraph([]Segment{{0, 1}}, 1, 0, 0, false, nil, nil)
	if err != nil || legacy != "[0:v]trim=start=0:end=1,select='(gte(t,0)*lt(t,1))',settb=1/10000000,setpts='if(eq(N,0),0,(PTS+(0))/1)',trim=end=1[outv]" {
		t.Fatalf("legacy graph changed: %s (%v)", legacy, err)
	}
	unity, err := buildExportFilterGraph([]Segment{{0, 1}}, 1, 0, 0, true, nil, nil)
	if err != nil || strings.Contains(unity, "atempo") || strings.Contains(unity, "pad_dur") || !strings.Contains(unity, "anull,apad,atrim=duration=1[outa]") {
		t.Fatal("unity-speed audio changed content through WSOLA")
	}
	bsf := exportPacketDurationFilter(1.5)
	if bsf != "setts=pts=PTS:dts=DTS:duration='min(DURATION,max(1,ceil(1.5/TB)-PTS))'" {
		t.Fatal("packet duration filter can rewrite PTS or DTS:", bsf)
	}
}

func TestZoomExportIntegerBoundaryMapping(t *testing.T) {
	segments := []Segment{{.6, 1.1}, {1.35, 1.75}}
	if got := exportSegmentOffset(segments, 0); got != "if(lt(PTS,13500000),-6000000,-8500000)" {
		t.Fatal("boundary or offset returned floating seconds:", got)
	}
	graph, err := buildExportFilterGraph(segments, .75, 720, 60, false, nil, nil)
	if err != nil || !strings.Contains(graph, "fps=60,trim=end=") || strings.Contains(graph, "lt(T,") || strings.Contains(graph, "/TB)") {
		t.Fatal("timeline is not integer-based or FPS is not clipped:", err, graph)
	}
	if _, err := exportLogicalDuration([]Segment{{0, float64(math.MaxInt64)}}, 1); err == nil {
		t.Fatal("integer timebase overflow was accepted")
	}
}

func TestZoomExportExactIntegerRange(t *testing.T) {
	limitSeconds := float64(exportMaxExactTimelineTicks) / float64(exportTimelineTicksPerSecond)
	inside := math.Nextafter(limitSeconds, 0)
	if _, err := exportLogicalDuration([]Segment{{0, inside}}, 1); err != nil {
		t.Fatal("safe binary64 integer range rejected:", err)
	}
	for _, end := range []float64{math.Nextafter(limitSeconds, math.Inf(1)), float64(math.MaxInt64) / float64(exportTimelineTicksPerSecond), math.MaxFloat64} {
		if _, err := exportLogicalDuration([]Segment{{0, end}}, 1); err == nil {
			t.Fatalf("inexact/overflowing ticks accepted: %.17g", end)
		}
	}
	if _, err := exportLogicalDuration([]Segment{{inside - 1, inside}}, .5); err != nil {
		t.Fatal("safe large key and negative offset rejected:", err)
	}
}

func TestZoomExportBalancedTreeAndPruning(t *testing.T) {
	var events []ZoomEvent
	for i := 0; i < 4096; i++ {
		kind := "down"
		if i%2 != 0 {
			kind = "up"
		}
		events = append(events, ZoomEvent{Kind: kind, Time: float64(i) / 10, X: .3, Y: .7})
	}
	program, err := CompileZoom(events, 640, 360, 410)
	if err != nil {
		t.Fatal(err)
	}
	axes, err := zoomExportAxes(program, Segment{0, 410})
	if err != nil {
		t.Fatal(err)
	}
	for _, expression := range axes {
		depth, maximum := 0, 0
		for _, char := range expression {
			if char == '(' {
				depth++
				if depth > maximum {
					maximum = depth
				}
			} else if char == ')' {
				depth--
			}
		}
		if depth != 0 || maximum > 32 {
			t.Fatalf("expression depth=%d maximum=%d", depth, maximum)
		}
	}
	pruned, err := zoomExportAxes(program, Segment{200, 200.08})
	if err != nil || len(pruned[0]) >= len(axes[0])/100 {
		t.Fatal("cut repeated unreachable event history")
	}
	if !strings.Contains(pruned[0], "t-(200)") {
		t.Fatal("cut lost original polynomial origin")
	}
	program.Phases[0].TY[2] = math.NaN()
	if _, err := zoomExportAxes(program, Segment{0, 1}); err == nil {
		t.Fatal("invalid coefficients reached FFmpeg")
	}
}

func TestZoomExportWarningAndTemporaryFiles(t *testing.T) {
	directory := t.TempDir()
	job := filepath.Join(directory, "job.json")
	if err := writeZoomExportWarning(job, "原始中文提示"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(job + ".warning.txt")
	if string(data) != "原始中文提示" {
		t.Fatal("warning was not UTF-8")
	}
	if err := writeZoomExportWarning(job, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(job + ".warning.txt"); !os.IsNotExist(err) {
		t.Fatal("stale warning remained")
	}
	if err := os.Mkdir(job+".warning.txt", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(job+".warning.txt", "occupied"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := writeZoomExportWarning(job, "warning"); err == nil {
		t.Fatal("warning write failure was hidden")
	}
	if err := writeZoomExportWarning(job, ""); err == nil {
		t.Fatal("warning cleanup failure was hidden")
	}
	graph := "[0:v]null[中文]"
	path, err := writeExportFilterGraph(filepath.Join(directory, "export.mp4"), graph)
	if err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	if string(data) != graph || filepath.Dir(path) != directory {
		t.Fatal("temporary graph changed encoding or directory")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := runExportWithZoom(filepath.Join(directory, "missing-ffmpeg.exe"), "missing.mp4", filepath.Join(directory, "out.mp4"), []Segment{{0, 1}}, 1, 0, 0, false, nil, nil); err == nil {
		t.Fatal("missing executable succeeded")
	}
	matches, _ := filepath.Glob(filepath.Join(directory, ".cliprec-filter-*.txt"))
	if len(matches) != 0 {
		t.Fatalf("filter file leaked on failed export: %v", matches)
	}
}
