package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
)

//go:embed zoom_spec.json
var zoomSpecJSON []byte

const ZoomSidecarVersion = 1

type ZoomSpec struct {
	Version           int     `json:"version"`
	Scale             float64 `json:"scale"`
	TransitionSeconds float64 `json:"transitionSeconds"`
	Epsilon           float64 `json:"epsilon"`
	Easing            string  `json:"easing"`
	CoordinateSpace   string  `json:"coordinateSpace"`
	PhaseTime         string  `json:"phaseTime"`
	DimensionQuantum  int     `json:"dimensionQuantum"`
	DimensionRounding string  `json:"dimensionRounding"`
	OffsetRounding    string  `json:"offsetRounding"`
	MaxEvents         int     `json:"maxEvents"`
	MaxSidecarBytes   int64   `json:"maxSidecarBytes"`
}

func ZoomSpecJSON() []byte { return append([]byte(nil), zoomSpecJSON...) }

func DefaultZoomSpec() ZoomSpec {
	var spec ZoomSpec
	if err := json.Unmarshal(zoomSpecJSON, &spec); err != nil {
		panic("invalid embedded zoom specification: " + err.Error())
	}
	return spec
}

// Keep the saved numeric policy meaningful when the default policy changes.
// A different expression/coordinate/rounding language needs a version upgrade.
func validateZoomSpec(spec ZoomSpec) error {
	current := DefaultZoomSpec()
	if spec.Version != current.Version || spec.Easing != current.Easing || spec.CoordinateSpace != current.CoordinateSpace ||
		spec.PhaseTime != current.PhaseTime || spec.DimensionQuantum != current.DimensionQuantum ||
		spec.DimensionRounding != current.DimensionRounding || spec.OffsetRounding != current.OffsetRounding ||
		!finiteZoom(spec.Scale) || spec.Scale < 1 || spec.Scale > 4 ||
		!finiteZoom(spec.TransitionSeconds) || spec.TransitionSeconds < .000001 || spec.TransitionSeconds > 2 ||
		!finiteZoom(spec.Epsilon) || spec.Epsilon <= 0 || spec.Epsilon > .000001 ||
		spec.MaxEvents < 1 || spec.MaxEvents > current.MaxEvents || spec.MaxSidecarBytes < 1 || spec.MaxSidecarBytes > current.MaxSidecarBytes {
		return errors.New("unsupported zoom specification")
	}
	return nil
}

type ZoomEvent struct {
	Kind string  `json:"kind"`
	Time float64 `json:"time"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
}

type ZoomAffine struct {
	S  float64 `json:"s"`
	TX float64 `json:"tx"`
	TY float64 `json:"ty"`
}

// Coefficients are ascending powers, evaluated at dt = sourceTime - Origin.
// Start is inclusive and End exclusive except for the final source endpoint.
type ZoomPhase struct {
	Start  float64    `json:"start"`
	End    float64    `json:"end"`
	Origin float64    `json:"origin"`
	S      [4]float64 `json:"s"`
	TX     [4]float64 `json:"tx"`
	TY     [4]float64 `json:"ty"`
}

// WinPS 5.1 may parse JSON numbers through Decimal before converting to double.
// Publish derived bits as well, without keeping a second mutable copy of state.
// Order: start, end, origin, s[0..3], tx[0..3], ty[0..3].
func (phase ZoomPhase) MarshalJSON() ([]byte, error) {
	type numericPhase ZoomPhase
	values := []float64{phase.Start, phase.End, phase.Origin}
	values = append(values, phase.S[:]...)
	values = append(values, phase.TX[:]...)
	values = append(values, phase.TY[:]...)
	return json.Marshal(struct {
		numericPhase
		Binary64 []string `json:"binary64"`
	}{numericPhase: numericPhase(phase), Binary64: zoomBinary64(values...)})
}

type ZoomProgram struct {
	Version  int         `json:"version"`
	Spec     ZoomSpec    `json:"spec"`
	Width    int         `json:"width"`
	Height   int         `json:"height"`
	Duration float64     `json:"duration"`
	Phases   []ZoomPhase `json:"phases"`
}

// Order: duration, spec.epsilon. Numeric fields remain available to ordinary
// consumers; exact-bit consumers use this derived transport representation.
func (program ZoomProgram) MarshalJSON() ([]byte, error) {
	type numericProgram ZoomProgram
	return json.Marshal(struct {
		numericProgram
		Binary64 []string `json:"binary64"`
	}{numericProgram: numericProgram(program), Binary64: zoomBinary64(program.Duration, program.Spec.Epsilon)})
}

func zoomBinary64(values ...float64) []string {
	bits := make([]string, len(values))
	for i, value := range values {
		bits[i] = fmt.Sprintf("%016x", math.Float64bits(value))
	}
	return bits
}

// Width/Height are the quantized scale dimensions, before the fixed source-size
// crop. SX/SY/TX/TY are the resulting normalized affine transform.
type ZoomViewport struct {
	X      int     `json:"x"`
	Y      int     `json:"y"`
	Width  int     `json:"width"`
	Height int     `json:"height"`
	SX     float64 `json:"sx"`
	SY     float64 `json:"sy"`
	TX     float64 `json:"tx"`
	TY     float64 `json:"ty"`
}

func finiteZoom(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

func validateZoomEvents(events []ZoomEvent, spec ZoomSpec, duration float64, checkEnd bool) error {
	if len(events) > spec.MaxEvents {
		return errors.New("too many zoom events")
	}
	previous := 0.0
	for i, event := range events {
		if !finiteZoom(event.Time) || !finiteZoom(event.X) || !finiteZoom(event.Y) || event.Time < 0 || (i > 0 && event.Time < previous) {
			return fmt.Errorf("invalid zoom event %d time or number", i)
		}
		if checkEnd && event.Time > duration {
			return fmt.Errorf("zoom event %d exceeds source duration", i)
		}
		switch event.Kind {
		case "down":
			if event.X < 0 || event.X >= 1 || event.Y < 0 || event.Y >= 1 {
				return fmt.Errorf("zoom event %d anchor is outside source", i)
			}
		case "up", "cancel":
		default:
			return fmt.Errorf("unknown zoom event %d kind", i)
		}
		previous = event.Time
	}
	return nil
}

func CompileZoom(events []ZoomEvent, width, height int, duration float64) (ZoomProgram, error) {
	return CompileZoomWithSpec(events, DefaultZoomSpec(), width, height, duration)
}

func CompileZoomWithSpec(events []ZoomEvent, spec ZoomSpec, width, height int, duration float64) (ZoomProgram, error) {
	program := ZoomProgram{Version: ZoomSidecarVersion, Spec: spec, Width: width, Height: height, Duration: duration, Phases: make([]ZoomPhase, 0)}
	if err := validateZoomSpec(spec); err != nil {
		return program, err
	}
	// The bound also keeps malicious dimensions away from float-to-int overflow.
	if width < 1 || height < 1 || width > 65536 || height > 65536 || !finiteZoom(duration) || duration < 0 {
		return program, errors.New("invalid zoom source dimensions or duration")
	}
	if err := validateZoomEvents(events, spec, duration, true); err != nil {
		return program, err
	}
	if len(events) == 0 {
		return program, nil
	}
	identity := ZoomAffine{S: 1}
	target := identity
	curve := ZoomPhase{S: [4]float64{1}}
	cursor := 0.0
	held := false
	advance := func(until float64) {
		if cursor < until && cursor < curve.End {
			part := curve
			part.Start, part.End = cursor, math.Min(until, curve.End)
			program.Phases = append(program.Phases, part)
			cursor = part.End
		}
		if cursor < until {
			program.Phases = append(program.Phases, ZoomPhase{Start: cursor, End: until, Origin: cursor,
				S: [4]float64{target.S}, TX: [4]float64{target.TX}, TY: [4]float64{target.TY}})
			cursor = until
		}
	}
	for _, event := range events {
		if event.Kind == "down" && held || event.Kind != "down" && !held {
			continue // Auto-repeat down and an orphan up never restart an animation.
		}
		advance(event.Time)
		from := target
		if event.Time < curve.End {
			from = evaluateZoomPhase(curve, event.Time)
		}
		held = event.Kind == "down"
		target = identity
		if held {
			target = ZoomAffine{S: spec.Scale, TX: (1 - spec.Scale) * event.X, TY: (1 - spec.Scale) * event.Y}
		}
		curve = ZoomPhase{Start: event.Time, End: event.Time + spec.TransitionSeconds, Origin: event.Time,
			S:  zoomEaseCoefficients(from.S, target.S, spec.TransitionSeconds),
			TX: zoomEaseCoefficients(from.TX, target.TX, spec.TransitionSeconds),
			TY: zoomEaseCoefficients(from.TY, target.TY, spec.TransitionSeconds)}
	}
	advance(duration)
	return program, nil
}

func zoomEaseCoefficients(from, to, duration float64) [4]float64 {
	delta := to - from
	return [4]float64{from, 0, 3 * delta / (duration * duration), -2 * delta / (duration * duration * duration)}
}

func zoomPolynomial(c [4]float64, dt float64) float64 {
	return ((c[3]*dt+c[2])*dt+c[1])*dt + c[0]
}

func evaluateZoomPhase(phase ZoomPhase, seconds float64) ZoomAffine {
	dt := seconds - phase.Origin
	return ZoomAffine{S: zoomPolynomial(phase.S, dt), TX: zoomPolynomial(phase.TX, dt), TY: zoomPolynomial(phase.TY, dt)}
}

func EvaluateZoom(program ZoomProgram, seconds float64) ZoomAffine {
	if !finiteZoom(seconds) || seconds < 0 || seconds > program.Duration || len(program.Phases) == 0 {
		return ZoomAffine{S: 1}
	}
	i := sort.Search(len(program.Phases), func(i int) bool { return program.Phases[i].End > seconds })
	if i == len(program.Phases) {
		i-- // Evaluate the final endpoint without extending beyond the recording.
	}
	phase := program.Phases[i]
	if seconds < phase.Start || seconds > phase.End {
		return ZoomAffine{S: 1}
	}
	return evaluateZoomPhase(phase, seconds)
}

func EvaluateViewport(program ZoomProgram, seconds float64) ZoomViewport {
	view := ZoomViewport{Width: program.Width, Height: program.Height, SX: 1, SY: 1}
	affine := EvaluateZoom(program, seconds)
	if program.Width < 1 || program.Height < 1 || !finiteZoom(affine.S) || affine.S <= 1+program.Spec.Epsilon {
		return view
	}
	quantum := float64(program.Spec.DimensionQuantum)
	if quantum < 1 || !finiteZoom(affine.TX) || !finiteZoom(affine.TY) {
		return view
	}
	view.Width = int(quantum * math.Ceil(float64(program.Width)*affine.S/quantum))
	view.Height = int(quantum * math.Ceil(float64(program.Height)*affine.S/quantum))
	ax := math.Max(0, math.Min(1, -affine.TX/(affine.S-1)))
	ay := math.Max(0, math.Min(1, -affine.TY/(affine.S-1)))
	view.X = int(math.Floor(float64(view.Width-program.Width)*ax + .5))
	view.Y = int(math.Floor(float64(view.Height-program.Height)*ay + .5))
	view.SX, view.SY = float64(view.Width)/float64(program.Width), float64(view.Height)/float64(program.Height)
	view.TX, view.TY = -float64(view.X)/float64(program.Width), -float64(view.Y)/float64(program.Height)
	return view
}
