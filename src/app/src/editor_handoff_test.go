package main

import (
	"math"
	"testing"
	"time"
)

func TestEditorWaitStagesAndCancellation(t *testing.T) {
	for _, tc := range []struct {
		phase recordingSessionPhase
		text  string
		allow bool
	}{{recordingSessionStopping, "正在整理视频…", true}, {recordingSessionCanceling, "正在取消录制…", false}, {recordingSessionComplete, "正在打开剪辑…", false}, {recordingSessionFailed, "正在整理视频…", false}} {
		view := editorWaitPresentation(tc.phase)
		if view.message != tc.text || view.canCancel != tc.allow {
			t.Fatalf("incorrect stage: %+v", view)
		}
		button := editorWaitCancelRect()
		want := toolNone
		if tc.allow {
			want = toolDiscard
		}
		if got := editorWaitHit(view, button.X+button.W/2, button.Y+button.H/2); got != want {
			t.Fatalf("cancel hit=%v want=%v", got, want)
		}
		for _, p := range []winPoint{{130, 20}, {470, 20}, {0, 0}, {500, 55}} {
			if editorWaitHit(view, int(p.X), int(p.Y)) != toolNone {
				t.Fatal("Hidden/disabled recording controls remained clickable")
			}
		}
	}
	if toolbarHit(true, 169, 20) != toolAnnotate || toolbarHit(true, 270, 20) != toolPause {
		t.Fatal("Normal recording toolbar changed")
	}
}

func TestEditorWaitMotionAndRefresh(t *testing.T) {
	for _, tc := range []struct {
		at   time.Duration
		want float64
	}{{0, 0}, {275 * time.Millisecond, math.Pi / 2}, {editorWaitPeriod, 0}} {
		at := time.Unix(0, int64(tc.at))
		if math.Abs(editorWaitAngle(at, true)-tc.want) > 1e-9 || editorWaitAngle(at, false) != 0 {
			t.Fatal("Spinner clock or reduced-motion state is incorrect")
		}
	}
	if toolbarRefreshInterval(true, true) != 33 || toolbarRefreshInterval(true, false) != 500 || toolbarRefreshInterval(false, true) != 500 {
		t.Fatal("Busy cadence leaked into steady recording or reduced motion")
	}
}
