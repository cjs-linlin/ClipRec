package main

import (
	"math"
	"time"
)

const toolbarNormalInterval = 500
const toolbarBusyInterval = 33
const editorWaitPeriod = 1100 * time.Millisecond

type editorWaitView struct {
	message   string
	canCancel bool
}

func editorWaitPresentation(phase recordingSessionPhase) editorWaitView {
	switch phase {
	case recordingSessionStopping:
		return editorWaitView{"正在整理视频…", true}
	case recordingSessionCanceling:
		return editorWaitView{"正在取消录制…", false}
	case recordingSessionComplete:
		return editorWaitView{"正在打开剪辑…", false}
	default:
		return editorWaitView{"正在整理视频…", false}
	}
}

func editorWaitCancelRect() PointRect {
	// Never move discard under the pointer that just pressed Stop: a second
	// click must remain harmless instead of deleting the completed recording.
	_, buttons := toolbarLayout(true)
	for _, button := range buttons {
		if button.action == toolDiscard {
			return button.rect
		}
	}
	return PointRect{}
}

func editorWaitHit(view editorWaitView, x, y int) toolbarAction {
	if view.canCancel && containsPoint(editorWaitCancelRect(), x, y) {
		return toolDiscard
	}
	return toolNone
}

func editorWaitAngle(at time.Time, motion bool) float64 {
	if !motion {
		return 0
	}
	return float64(at.UnixNano()%int64(editorWaitPeriod)) / float64(editorWaitPeriod) * 2 * math.Pi
}

func toolbarRefreshInterval(busy, motion bool) int {
	if busy && motion {
		return toolbarBusyInterval
	}
	return toolbarNormalInterval
}
