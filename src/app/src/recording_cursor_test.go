package main

import (
	"errors"
	"testing"
)

type fakeCursorAPI struct {
	armed, restored, failRestore bool
	copyCount, replaceCount      int
	failCopy, failReplace        int
	seen                         map[uintptr]bool
	guardError                   error
}

func (f *fakeCursorAPI) operations(t *testing.T) cursorOperations {
	t.Helper()
	f.seen = make(map[uintptr]bool)
	return cursorOperations{
		arm: func() error {
			if f.guardError != nil {
				return f.guardError
			}
			f.armed = true
			return nil
		},
		disarm: func() {
			if !f.restored {
				t.Fatal("guard disarmed before restore")
			}
			f.armed = false
		},
		load: func() uintptr { return 99 },
		copy: func(source uintptr) uintptr {
			if !f.armed || source != 99 {
				t.Fatal("copy before guard or invalid shared handle")
			}
			f.copyCount++
			if f.failCopy == f.copyCount {
				return 0
			}
			return uintptr(100 + f.copyCount)
		},
		replace: func(owned uintptr, id uint32) bool {
			if !f.armed || owned == 99 || f.seen[owned] {
				t.Fatal("shared/reused cursor handle or unarmed guard")
			}
			f.seen[owned] = true
			f.replaceCount++
			return f.failReplace != f.replaceCount
		},
		restore: func() bool {
			if f.failRestore {
				return false
			}
			f.restored = true
			return true
		},
	}
}

func TestRecordingPointerCopiesEveryConsumedHandleAndRestores(t *testing.T) {
	f := &fakeCursorAPI{}
	api := f.operations(t)
	var c cursorReplacement
	if err := c.apply(api); err != nil {
		t.Fatal(err)
	}
	if !c.active || !c.dirty || !f.armed || f.copyCount != len(systemCursorIDs) {
		t.Fatal("incomplete hand replacement")
	}
	if err := c.apply(api); err != nil || f.copyCount != len(systemCursorIDs) {
		t.Fatal("reselecting hand should not replace twice")
	}
	if err := c.reset(api); err != nil {
		t.Fatal(err)
	}
	if c.active || c.dirty || f.armed || !f.restored {
		t.Fatal("restore did not clear state and disarm guard")
	}
}

func TestCursorFailureRollsBackPartialReplacement(t *testing.T) {
	for _, f := range []*fakeCursorAPI{{failCopy: 3}, {failReplace: 4}} {
		api := f.operations(t)
		var c cursorReplacement
		if c.apply(api) == nil {
			t.Fatal("accepted failed replacement")
		}
		if c.dirty || c.active || f.armed || !f.restored {
			t.Fatal("partial replacement was not rolled back")
		}
	}
}

func TestCursorNeverChangesWithoutReadyGuard(t *testing.T) {
	f := &fakeCursorAPI{guardError: errors.New("guard unavailable")}
	var c cursorReplacement
	if c.apply(f.operations(t)) == nil || f.copyCount != 0 || f.replaceCount != 0 || c.dirty {
		t.Fatal("changed system cursors before guard ready")
	}
}

func TestFailedRestoreKeepsWatchdogArmedUntilRetry(t *testing.T) {
	f := &fakeCursorAPI{}
	api := f.operations(t)
	var c cursorReplacement
	if err := c.apply(api); err != nil {
		t.Fatal(err)
	}
	f.failRestore = true
	if c.reset(api) == nil || !f.armed || !c.dirty {
		t.Fatal("failed restore disarmed watchdog")
	}
	f.failRestore = false
	if err := c.reset(api); err != nil {
		t.Fatal(err)
	}
	if c.dirty || f.armed {
		t.Fatal("retry did not complete restoration")
	}
}

func TestMouseOnlySessionDoesNotResetUserCursors(t *testing.T) {
	f := &fakeCursorAPI{}
	var c cursorReplacement
	if err := c.reset(f.operations(t)); err != nil || f.restored {
		t.Fatal("mouse-only recording unnecessarily modified system cursors")
	}
}

func TestActivePointerStillRequiresLiveGuard(t *testing.T) {
	f := &fakeCursorAPI{}
	api := f.operations(t)
	var c cursorReplacement
	if err := c.apply(api); err != nil {
		t.Fatal(err)
	}
	f.guardError = errors.New("guard has exited")
	if c.apply(api) == nil {
		t.Fatal("active hand bypassed failed guard")
	}
	if f.copyCount != len(systemCursorIDs) {
		t.Fatal("retried system mutation without a guard")
	}
}

func TestOwnedRecordingPointerIsReleasedOnEveryApplyPath(t *testing.T) {
	for _, f := range []*fakeCursorAPI{{}, {guardError: errors.New("not ready")}, {failCopy: 3}, {failReplace: 4}} {
		api := f.operations(t)
		released := 0
		api.release = func(source uintptr) {
			if source != 99 {
				t.Fatal("released wrong cursor")
			}
			released++
		}
		var c cursorReplacement
		_ = c.apply(api)
		if released != 1 {
			t.Fatal("owned source cursor leaked or released twice")
		}
	}
}
