package main

import (
	"context"
	"encoding/json"
	"os"
	"time"
)

// Prefetch in the already-running Go host, concurrently with PowerShell's cold
// start. The editor polls only an atomically published result, never a partial
// JSON file. cleanup joins the worker before deleting its exact owned paths.
func prefetchEditorZoom(video, probe string) (string, func()) {
	if _, err := os.Stat(ZoomSidecarPath(video)); err != nil {
		return "", func() {}
	}
	f, err := os.CreateTemp("", "cliprec-editor-zoom-*.json")
	if err != nil {
		return "", func() {}
	}
	path := f.Name()
	_ = f.Close()
	_ = os.Remove(path)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer cancel()
		started := time.Now()
		source, err := probeZoomSourceContext(ctx, probe, video)
		program, warning := ZoomProgram{}, ""
		if err == nil {
			program, warning = ReadZoomSidecar(video, source)
		} else {
			warning = "放大效果已停用：" + err.Error()
		}
		data, marshalErr := json.Marshal(struct {
			Program   ZoomProgram `json:"program"`
			Warning   string      `json:"warning"`
			Source    ZoomSource  `json:"source"`
			ElapsedMS float64     `json:"elapsedMs"`
		}{program, warning, source, float64(time.Since(started).Microseconds()) / 1000})
		if marshalErr == nil {
			marshalErr = os.WriteFile(path+".tmp", data, 0600)
		}
		if marshalErr == nil {
			marshalErr = os.Rename(path+".tmp", path)
		}
		if marshalErr != nil {
			_ = os.WriteFile(path+".error.txt", []byte(marshalErr.Error()), 0600)
		}
	}()
	return path, func() {
		cancel()
		<-done
		for _, p := range []string{path, path + ".tmp", path + ".error.txt"} {
			_ = os.Remove(p)
		}
	}
}
