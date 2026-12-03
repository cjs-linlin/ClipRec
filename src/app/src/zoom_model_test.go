package main

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func requireZoomAffine(t *testing.T, got, want ZoomAffine) {
	t.Helper()
	if math.Abs(got.S-want.S) > 1e-10 || math.Abs(got.TX-want.TX) > 1e-10 || math.Abs(got.TY-want.TY) > 1e-10 {
		t.Fatalf("affine got %+v want %+v", got, want)
	}
}

func TestZoomJSONPreservesExactBinary64Transport(t *testing.T) {
	phase := ZoomPhase{Start: .536, End: .75, Origin: .5, S: [4]float64{1.25, 0, 12, -32},
		TX: [4]float64{-.1, 0, -6, 16}, TY: [4]float64{-.02, 0, 23.759999999999998, -63.36}}
	program := ZoomProgram{Version: ZoomSidecarVersion, Spec: DefaultZoomSpec(), Width: 640, Height: 360,
		Duration: 1.536, Phases: []ZoomPhase{phase}}
	data, err := json.Marshal(program)
	if err != nil {
		t.Fatal(err)
	}
	var transported struct {
		Version  int      `json:"version"`
		Width    int      `json:"width"`
		Duration float64  `json:"duration"`
		Binary64 []string `json:"binary64"`
		Spec     ZoomSpec `json:"spec"`
		Phases   []struct {
			Start, End, Origin float64
			S, TX, TY          [4]float64
			Binary64           []string `json:"binary64"`
		} `json:"phases"`
	}
	if err := json.Unmarshal(data, &transported); err != nil {
		t.Fatal(err)
	}
	if transported.Version != program.Version || transported.Width != program.Width || transported.Duration != program.Duration || transported.Spec != program.Spec || len(transported.Phases) != 1 {
		t.Fatal("numeric program fields were replaced or lost")
	}
	assertBits := func(bits []string, values []float64) {
		t.Helper()
		if len(bits) != len(values) {
			t.Fatalf("binary64 length: got %d want %d", len(bits), len(values))
		}
		for i, value := range values {
			parsed, err := strconv.ParseUint(bits[i], 16, 64)
			if err != nil || len(bits[i]) != 16 || parsed != math.Float64bits(value) {
				t.Fatalf("binary64[%d]=%s, want %016x", i, bits[i], math.Float64bits(value))
			}
		}
	}
	assertBits(transported.Binary64, []float64{program.Duration, program.Spec.Epsilon})
	values := []float64{phase.Start, phase.End, phase.Origin}
	values = append(values, phase.S[:]...)
	values = append(values, phase.TX[:]...)
	values = append(values, phase.TY[:]...)
	assertBits(transported.Phases[0].Binary64, values)
	if transported.Phases[0].Binary64[13] != "4037c28f5c28f5c2" {
		t.Fatal("known WinPS Decimal-roundtrip regression lost original coefficient bits")
	}
	if transported.Phases[0].TY != phase.TY || transported.Phases[0].S != phase.S || transported.Phases[0].TX != phase.TX {
		t.Fatal("numeric coefficients were changed")
	}
	// Every marshal derives bits from current fields rather than stale metadata.
	program.Phases[0].TY[2] = math.Nextafter(phase.TY[2], math.Inf(1))
	data, err = json.Marshal(program)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &transported); err != nil {
		t.Fatal(err)
	}
	if transported.Phases[0].Binary64[13] != "4037c28f5c28f5c3" {
		t.Fatal("derived binary64 did not track changed coefficient")
	}
}

func mustCompileZoom(t *testing.T, events []ZoomEvent, duration float64) ZoomProgram {
	t.Helper()
	program, err := CompileZoom(events, 640, 360, duration)
	if err != nil {
		t.Fatal(err)
	}
	return program
}

func TestZoomModelGoldenHoldRelease(t *testing.T) {
	program := mustCompileZoom(t, []ZoomEvent{{Kind: "down", Time: .5, X: .8, Y: .2}, {Kind: "up", Time: 1}}, 2)
	for _, sample := range []struct {
		time float64
		want ZoomAffine
	}{
		{0, ZoomAffine{S: 1}}, {.5, ZoomAffine{S: 1}},
		{.625, ZoomAffine{S: 1.5, TX: -.4, TY: -.1}},
		{.75, ZoomAffine{S: 2, TX: -.8, TY: -.2}},
		{1, ZoomAffine{S: 2, TX: -.8, TY: -.2}},
		{1.125, ZoomAffine{S: 1.5, TX: -.4, TY: -.1}},
		{1.25, ZoomAffine{S: 1}}, {2, ZoomAffine{S: 1}},
	} {
		requireZoomAffine(t, EvaluateZoom(program, sample.time), sample.want)
	}
	for i, phase := range program.Phases {
		if phase.End <= phase.Start || i > 0 && program.Phases[i-1].End != phase.Start {
			t.Fatalf("invalid partition at %+v", phase)
		}
	}
}

func TestZoomModelShortPressAndReanchorContinuity(t *testing.T) {
	first := []ZoomEvent{{Kind: "down", X: .8, Y: .2}, {Kind: "up", Time: .1}}
	short := mustCompileZoom(t, first, 1)
	requireZoomAffine(t, EvaluateZoom(short, .1), ZoomAffine{S: 1.352, TX: -.2816, TY: -.0704})
	requireZoomAffine(t, EvaluateZoom(short, .225), ZoomAffine{S: 1.176, TX: -.1408, TY: -.0352})
	requireZoomAffine(t, EvaluateZoom(short, .35), ZoomAffine{S: 1})
	repress := mustCompileZoom(t, append(first, ZoomEvent{Kind: "down", Time: .18, X: .1, Y: .9}), 1)
	from := EvaluateZoom(short, .18)
	requireZoomAffine(t, EvaluateZoom(repress, .18), from)
	requireZoomAffine(t, EvaluateZoom(repress, .305), ZoomAffine{S: (from.S + 2) / 2, TX: (from.TX - .1) / 2, TY: (from.TY - .9) / 2})
	requireZoomAffine(t, EvaluateZoom(repress, .43), ZoomAffine{S: 2, TX: -.1, TY: -.9})
	for _, phase := range repress.Phases[1:] {
		a, b := EvaluateZoom(repress, phase.Start-1e-9), EvaluateZoom(repress, phase.Start)
		if math.Abs(a.S-b.S) > 1e-6 || math.Abs(a.TX-b.TX) > 1e-6 || math.Abs(a.TY-b.TY) > 1e-6 {
			t.Fatalf("discontinuous at %.9f", phase.Start)
		}
	}
}

func TestZoomModelRepeatOrphanCancelAndSourceCut(t *testing.T) {
	base := mustCompileZoom(t, []ZoomEvent{{Kind: "down", Time: .1, X: .25, Y: .75}, {Kind: "cancel", Time: .8}}, 1.5)
	noisy := mustCompileZoom(t, []ZoomEvent{{Kind: "up"}, {Kind: "down", Time: .1, X: .25, Y: .75},
		{Kind: "down", Time: .2, X: .9, Y: .1}, {Kind: "cancel", Time: .8}, {Kind: "up", Time: .9}}, 1.5)
	for i := 0; i <= 150; i++ {
		requireZoomAffine(t, EvaluateZoom(noisy, float64(i)/100), EvaluateZoom(base, float64(i)/100))
	}
	// A cut starting in hold evaluates source time; it does not replay entrance.
	requireZoomAffine(t, EvaluateZoom(base, .6), ZoomAffine{S: 2, TX: -.25, TY: -.75})
	for _, seconds := range []float64{-1, 2, math.NaN(), math.Inf(1)} {
		requireZoomAffine(t, EvaluateZoom(base, seconds), ZoomAffine{S: 1})
	}
	empty := mustCompileZoom(t, nil, 1)
	if len(empty.Phases) != 0 {
		t.Fatal("empty events should produce no phases")
	}
}

func TestZoomModelQuantizedViewport(t *testing.T) {
	program := mustCompileZoom(t, []ZoomEvent{{Kind: "down", X: .73125, Y: .6055555555555555}}, 1)
	view := EvaluateViewport(program, .125)
	// Mid-transition 1.5x => 960x540; source anchors stay in physical pixels.
	if view.Width != 960 || view.Height != 540 || view.X != 234 || view.Y != 109 || view.SX != 1.5 || view.SY != 1.5 || view.TX != -234.0/640 || view.TY != -109.0/360 {
		t.Fatalf("wrong quantized midpoint: %+v", view)
	}
	for _, anchor := range []float64{0, 639.0 / 640} {
		p := mustCompileZoom(t, []ZoomEvent{{Kind: "down", X: anchor, Y: 359.0 / 360}, {Kind: "up", Time: .5}}, 1)
		for i := 0; i <= 1000; i++ {
			v := EvaluateViewport(p, float64(i)/1000)
			if v.X < 0 || v.Y < 0 || v.X+640 > v.Width || v.Y+360 > v.Height || v.Width%2 != 0 || v.Height%2 != 0 {
				t.Fatalf("viewport escapes source: %+v", v)
			}
		}
	}
	identity := EvaluateViewport(program, 0)
	if identity.X != 0 || identity.Y != 0 || identity.Width != 640 || identity.Height != 360 || identity.SX != 1 || identity.SY != 1 {
		t.Fatalf("identity quantization: %+v", identity)
	}
	// Keep the original half-pixel fixture on its explicitly saved 1.5x policy.
	legacySpec := DefaultZoomSpec()
	legacySpec.Scale = 1.5
	legacy, err := CompileZoomWithSpec([]ZoomEvent{{Kind: "down", X: .25, Y: .25}}, legacySpec, 640, 360, 1)
	if err != nil {
		t.Fatal(err)
	}
	half := EvaluateViewport(legacy, .005)
	if half.Width != 642 || half.X != 1 {
		t.Fatalf("exact positive half-pixel must round upward: %+v", half)
	}
}

func TestZoomModelRejectsInvalidInputAndRetainsPolicy(t *testing.T) {
	for _, events := range [][]ZoomEvent{
		{{Kind: "down", Time: math.NaN()}}, {{Kind: "down", X: 1}}, {{Kind: "down", Y: -.1}},
		{{Kind: "down", X: math.Inf(1)}}, {{Kind: "up", Time: 1.1}}, {{Kind: "unknown"}},
		{{Kind: "down", Time: .2}, {Kind: "up", Time: .1}},
	} {
		if _, err := CompileZoom(events, 640, 360, 1); err == nil {
			t.Fatalf("accepted invalid events %+v", events)
		}
	}
	if _, err := CompileZoom(make([]ZoomEvent, DefaultZoomSpec().MaxEvents+1), 640, 360, 1); err == nil {
		t.Fatal("event limit not enforced")
	}
	for _, dimensions := range [][2]int{{0, 360}, {640, -1}, {65537, 360}} {
		if _, err := CompileZoom(nil, dimensions[0], dimensions[1], 1); err == nil {
			t.Fatal("invalid dimensions accepted")
		}
	}
	spec := DefaultZoomSpec()
	spec.Scale, spec.TransitionSeconds = 1.6, .5
	program, err := CompileZoomWithSpec([]ZoomEvent{{Kind: "down", X: .5, Y: .5}}, spec, 640, 360, 1)
	if err != nil {
		t.Fatal(err)
	}
	requireZoomAffine(t, EvaluateZoom(program, .5), ZoomAffine{S: 1.6, TX: -.3, TY: -.3})
	copyJSON := ZoomSpecJSON()
	copyJSON[0] = 'x'
	if ZoomSpecJSON()[0] != '{' {
		t.Fatal("caller mutated embedded policy")
	}
}

func TestZoomCrossLanguageFixture(t *testing.T) {
	directory := os.Getenv("CLIPREC_ZOOM_FIXTURE_DIR")
	if directory == "" {
		return
	}
	type sample struct {
		Seconds  float64      `json:"seconds"`
		Binary64 string       `json:"binary64"`
		Affine   ZoomAffine   `json:"affine"`
		Viewport ZoomViewport `json:"viewport"`
	}
	type fixtureCase struct {
		Name    string      `json:"name"`
		Program ZoomProgram `json:"program"`
		Samples []sample    `json:"samples"`
	}
	definitions := []struct {
		name   string
		events []ZoomEvent
	}{
		{"short", []ZoomEvent{{Kind: "down", X: .8, Y: .2}, {Kind: "up", Time: .1}}},
		{"repress-new-point", []ZoomEvent{{Kind: "down", X: .8, Y: .2}, {Kind: "up", Time: .1}, {Kind: "down", Time: .18, X: .1, Y: .9}, {Kind: "up", Time: .63}}},
		{"edge-origin", []ZoomEvent{{Kind: "down"}, {Kind: "up", Time: .75}}},
		{"edge-last-pixel", []ZoomEvent{{Kind: "down", X: 639.0 / 640, Y: 359.0 / 360}, {Kind: "up", Time: .75}}},
		{"cut-raw-time", []ZoomEvent{{Kind: "down", Time: .2, X: .73125, Y: .6055555555555555}, {Kind: "up", Time: 1.1}}},
		{"legacy-one-point-five", []ZoomEvent{{Kind: "down", Time: .2, X: .8, Y: .2}, {Kind: "up", Time: 1.1}}},
		{"legacy-empty", nil},
	}
	fixture := struct {
		Cases []fixtureCase `json:"cases"`
	}{}
	for _, definition := range definitions {
		c := fixtureCase{Name: definition.name, Program: mustCompileZoom(t, definition.events, 1.5)}
		if definition.name == "legacy-one-point-five" {
			legacySpec := DefaultZoomSpec()
			legacySpec.Scale = 1.5
			var err error
			c.Program, err = CompileZoomWithSpec(definition.events, legacySpec, 640, 360, 1.5)
			if err != nil {
				t.Fatal(err)
			}
		}
		for i := 0; i <= 90; i++ {
			seconds := float64(i) / 60
			c.Samples = append(c.Samples, sample{seconds, zoomBinary64(seconds)[0], EvaluateZoom(c.Program, seconds), EvaluateViewport(c.Program, seconds)})
		}
		for _, event := range definition.events {
			for _, seconds := range []float64{event.Time, event.Time + .125, event.Time + .25} {
				if seconds <= c.Program.Duration {
					c.Samples = append(c.Samples, sample{seconds, zoomBinary64(seconds)[0], EvaluateZoom(c.Program, seconds), EvaluateViewport(c.Program, seconds)})
				}
			}
		}
		fixture.Cases = append(fixture.Cases, c)
	}
	data, err := json.MarshalIndent(fixture, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(directory, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "fixture.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
}
