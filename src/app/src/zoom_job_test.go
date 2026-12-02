package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestZoomModelOfflineChildProtocol(t *testing.T) {
	dir := t.TempDir()
	video := filepath.Join(dir, "demo.mp4")
	ff, probe := findProgram("ffmpeg"), findProgram("ffprobe")
	if ff == "" || probe == "" {
		t.Fatal("local media tools required")
	}
	cmd := exec.Command(ff, "-v", "error", "-nostdin", "-f", "lavfi", "-i", "testsrc2=s=320x180:r=30:d=3", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", video)
	hideCommandWindow(cmd)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v %s", err, b)
	}
	source, err := probeZoomSource(probe, video)
	if err != nil {
		t.Fatal(err)
	}
	if source.FirstPTS != 0 || source.Width != 320 || source.Height != 180 || source.Duration != 3 {
		t.Fatalf("source %+v", source)
	}
	program, warning := loadVideoZoom(video, "missing-probe")
	if warning != "" || len(program.Phases) != 0 {
		t.Fatal("legacy missing sidecar must not probe or warn")
	}
	doc := ZoomSidecar{Version: ZoomSidecarVersion, Spec: DefaultZoomSpec(), Source: source, State: "complete", ClockTrusted: true, Events: []ZoomEvent{{Kind: "down", Time: .5, X: .75, Y: .25}, {Kind: "up", Time: 2}}}
	if err = WriteZoomSidecar(video, doc); err != nil {
		t.Fatal(err)
	}
	job := filepath.Join(dir, "job.json")
	output := filepath.Join(dir, "program.json")
	b, _ := json.Marshal(map[string]string{"source": video, "output": output})
	if err = os.WriteFile(job, b, 0600); err != nil {
		t.Fatal(err)
	}
	if err = runZoomModelJob(job); err != nil {
		t.Fatal(err)
	}
	b, err = os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Program ZoomProgram
		Warning string
	}
	if err = json.Unmarshal(b, &result); err != nil {
		t.Fatal(err)
	}
	if result.Warning != "" || EvaluateZoom(result.Program, 1).S != 1.5 {
		t.Fatalf("child protocol: %s", b)
	}
	if err = os.WriteFile(ZoomSidecarPath(video), []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	program, warning = loadVideoZoom(video, probe)
	if warning == "" || len(program.Phases) != 0 {
		t.Fatal("malformed must consistently disable with warning")
	}
	if err = WriteZoomSidecar(video, doc); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(video)
	if err = os.Chtimes(video, st.ModTime().AddDate(0, 0, -1), st.ModTime().AddDate(0, 0, -1)); err != nil {
		t.Fatal(err)
	}
	program, warning = loadVideoZoom(video, probe)
	if warning == "" || len(program.Phases) != 0 {
		t.Fatal("changed source must disable zoom")
	}
}
