package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
)

type ZoomSource struct {
	Name         string  `json:"name"`
	Bytes        int64   `json:"bytes"`
	ModTimeNanos int64   `json:"modTimeNanos"`
	Width        int     `json:"width"`
	Height       int     `json:"height"`
	Duration     float64 `json:"duration"`
	FirstPTS     float64 `json:"firstPTS"`
}

type ZoomSidecar struct {
	Version      int         `json:"version"`
	Spec         ZoomSpec    `json:"spec"`
	Source       ZoomSource  `json:"source"`
	State        string      `json:"state"`
	ClockTrusted bool        `json:"clockTrusted"`
	Warning      string      `json:"warning"`
	Events       []ZoomEvent `json:"events"`
}

func ZoomSidecarPath(video string) string {
	return strings.TrimSuffix(video, filepath.Ext(video)) + ".events.json"
}

func ValidateZoomSidecar(doc ZoomSidecar) error {
	if doc.Version != ZoomSidecarVersion {
		return errors.New("unsupported zoom sidecar version")
	}
	if err := validateZoomSpec(doc.Spec); err != nil {
		return err
	}
	finalized := doc.State == "complete" || doc.State == "interrupted"
	if !finalized && doc.State != "recording" && doc.State != "disabled" {
		return errors.New("invalid zoom sidecar state")
	}
	source := doc.Source
	if source.Name == "" || source.Name == "." || source.Name == ".." || strings.ContainsAny(source.Name, "/\\\x00") ||
		source.Bytes < 0 || source.ModTimeNanos < 0 || source.Width < 1 || source.Height < 1 || source.Width > 65536 || source.Height > 65536 ||
		!finiteZoom(source.Duration) || source.Duration < 0 || !finiteZoom(source.FirstPTS) {
		return errors.New("invalid zoom source metadata")
	}
	if finalized && (source.Bytes == 0 || source.ModTimeNanos == 0 || source.Duration <= 0) {
		return errors.New("finalized zoom sidecar needs complete source metadata")
	}
	return validateZoomEvents(doc.Events, doc.Spec, source.Duration, finalized)
}

// A checkpoint may be incomplete, but is never consumed as a trusted animation.
// The old valid file remains in place if any write, flush, close or replace fails.
func WriteZoomSidecar(video string, doc ZoomSidecar) error {
	return writeZoomSidecar(video, doc, os.Rename)
}

func writeZoomSidecar(video string, doc ZoomSidecar, replace func(string, string) error) error {
	if err := ValidateZoomSidecar(doc); err != nil {
		return err
	}
	if !strings.EqualFold(filepath.Base(video), doc.Source.Name) {
		return errors.New("zoom source name does not match video")
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	if int64(len(data)) > doc.Spec.MaxSidecarBytes {
		return errors.New("zoom sidecar exceeds size limit")
	}
	path := ZoomSidecarPath(video)
	file, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	temporary := file.Name()
	defer os.Remove(temporary)
	written, err := file.Write(data)
	if err == nil && written != len(data) {
		err = io.ErrShortWrite
	}
	if err != nil {
		_ = file.Close()
		return err
	}
	if err = file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return replace(temporary, path)
}

func emptyZoomProgram(source ZoomSource) ZoomProgram {
	return ZoomProgram{Version: ZoomSidecarVersion, Spec: DefaultZoomSpec(), Width: source.Width, Height: source.Height,
		Duration: source.Duration, Phases: make([]ZoomPhase, 0)}
}

func sameZoomSource(recorded, expected ZoomSource) bool {
	closeTime := func(a, b float64) bool {
		return finiteZoom(a) && finiteZoom(b) && math.Abs(a-b) <= math.Max(.000001, math.Abs(b)*.000000001)
	}
	complete := completeZoomSource(expected)
	return (expected.Name == "" || strings.EqualFold(recorded.Name, expected.Name)) &&
		(expected.Bytes == 0 || recorded.Bytes == expected.Bytes) &&
		(expected.ModTimeNanos == 0 || recorded.ModTimeNanos == expected.ModTimeNanos) &&
		(expected.Width == 0 || recorded.Width == expected.Width) &&
		(expected.Height == 0 || recorded.Height == expected.Height) &&
		(expected.Duration == 0 || closeTime(recorded.Duration, expected.Duration)) &&
		(!complete && expected.FirstPTS == 0 || closeTime(recorded.FirstPTS, expected.FirstPTS))
}

func completeZoomSource(source ZoomSource) bool {
	return source.Bytes > 0 && source.ModTimeNanos > 0 && source.Width > 0 && source.Height > 0 && source.Duration > 0
}

// Absence is normal for legacy recordings. Every other unusable sidecar returns
// an identity program plus an explicit warning, so preview and export agree.
// Production callers must pass complete probed metadata, not a partial fixture.
func ReadZoomSidecar(video string, expected ZoomSource) (ZoomProgram, string) {
	fallback := emptyZoomProgram(expected)
	fail := func(err error) (ZoomProgram, string) {
		return fallback, "缩放旁路文件不可用，已禁用放大：" + err.Error()
	}
	file, err := os.Open(ZoomSidecarPath(video))
	if os.IsNotExist(err) {
		return fallback, ""
	}
	if err != nil {
		return fail(err)
	}
	defer file.Close()
	limit := DefaultZoomSpec().MaxSidecarBytes
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return fail(err)
	}
	if int64(len(data)) > limit {
		return fail(errors.New("zoom sidecar exceeds size limit"))
	}
	var doc ZoomSidecar
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&doc); err != nil {
		return fail(err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return fail(errors.New("unexpected trailing sidecar content"))
	}
	if err := ValidateZoomSidecar(doc); err != nil {
		return fail(err)
	}
	// This version evaluates events in the editor's zero-based media clock.
	// Preserve real PTS metadata for diagnosis, but never shift video or audio
	// to make a nonzero presentation origin appear to satisfy that contract.
	finalized := doc.State == "complete" || doc.State == "interrupted"
	if finalized && doc.ClockTrusted && (math.Abs(doc.Source.FirstPTS) > doc.Spec.Epsilon ||
		completeZoomSource(expected) && (!finiteZoom(expected.FirstPTS) || math.Abs(expected.FirstPTS) > doc.Spec.Epsilon)) {
		return fallback, "成片首帧时间戳未归零，已禁用放大"
	}
	if !strings.EqualFold(doc.Source.Name, filepath.Base(video)) || !sameZoomSource(doc.Source, expected) {
		return fail(errors.New("source video identity or metadata changed"))
	}
	if doc.State != "complete" && doc.State != "interrupted" || !doc.ClockTrusted {
		warning := "未完成成片首帧校准，已禁用放大"
		if doc.Warning != "" {
			warning += "：" + doc.Warning
		}
		return fallback, warning
	}
	program, err := CompileZoomWithSpec(doc.Events, doc.Spec, doc.Source.Width, doc.Source.Height, doc.Source.Duration)
	if err != nil {
		return fail(fmt.Errorf("compile zoom: %w", err))
	}
	return program, doc.Warning
}
