package main

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func TestAudioGainJobContract(t *testing.T) {
	for _, tc := range []struct {
		json string
		want float64
		bad  bool
	}{
		{`{}`, 1, false}, {`{"gain":null}`, 1, false},
		{`{"gain":0}`, 0, false}, {`{"gain":1}`, 1, false}, {`{"gain":8}`, 8, false},
		{`{"gain":0.75}`, .75, false}, {`{"gain":-0.01}`, 0, true},
		{`{"gain":8.01}`, 0, true}, {`{"gain":"2"}`, 0, true},
		{`{"gain":false}`, 0, true}, {`{"gain":{}}`, 0, true},
		{`{"gain":1e999}`, 0, true}, {`{"gain":NaN}`, 0, true},
	} {
		t.Run(tc.json, func(t *testing.T) {
			var job ExportJob
			err := json.Unmarshal([]byte(tc.json), &job)
			gain := 0.0
			if err == nil {
				gain, err = exportAudioGain(job.Gain)
			}
			if (err != nil) != tc.bad || !tc.bad && gain != tc.want {
				t.Fatalf("gain=%g err=%v", gain, err)
			}
		})
	}
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -1, 9} {
		if _, err := exportAudioGain(&bad); err == nil {
			t.Fatalf("accepted %g", bad)
		}
	}
}

func TestAudioGainExportGraphPreservesUnityAndOrder(t *testing.T) {
	segments := []Segment{{.1, .5}, {.7, 1.3}}
	old, err := buildExportFilterGraph(segments, 2, 0, 0, true, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	unity, err := buildExportFilterGraph(segments, 2, 0, 0, true, nil, nil, 1)
	if err != nil || old != unity || strings.Contains(unity, "volume=") || strings.Contains(unity, "alimiter") {
		t.Fatalf("unity changed old path: %v\n%s", err, unity)
	}
	for _, gain := range []float64{0, .75, 8} {
		graph, err := buildExportFilterGraph(segments, 2, 0, 0, true, nil, nil, gain)
		if err != nil {
			t.Fatal(err)
		}
		filter := audioGainVolumeFilter(gain)
		if strings.Index(graph, "concat=n=2:v=0:a=1") > strings.Index(graph, "atempo=2") || strings.Index(graph, "atempo=2") > strings.Index(graph, filter) || !strings.Contains(graph, filter) || strings.LastIndex(graph, "atrim=duration=") < strings.Index(graph, filter) {
			t.Fatal("gain broke concat/tempo/final trim order:", graph)
		}
		if strings.Contains(graph, "alimiter") != (gain > 1) {
			t.Fatal("unexpected limiting:", graph)
		}
	}
	noAudio, err := buildExportFilterGraph(segments, 1, 0, 0, false, nil, nil, 8)
	if err != nil || strings.Contains(noAudio, "[outa]") || strings.Contains(noAudio, "volume=") {
		t.Fatal("gain manufactured audio", err, noAudio)
	}
}

func TestAudioGainCancelledCommandWaits(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := audioGainCommand(ctx, "must-not-start", nil); err != context.Canceled {
		t.Fatalf("cancelled command: %v", err)
	}
}
