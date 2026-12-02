//go:build windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func isolateGuardTest(t *testing.T) {
	t.Helper()
	guard, starting, recovery, epoch := cursorGuard, cursorGuardStarting, cursorRecoveryNeeded, cursorGuardNextEpoch
	results, launcher, api := cursorGuardResults, cursorGuardLauncher, recordCursorAPI
	tools, state, cursor := recordTools, toolbarState, recordCursor
	host, bar, captureStart, captureStop := hostWnd, barWnd, captureStarting, captureStopping
	cursorGuard, cursorGuardStarting, cursorRecoveryNeeded = cursorGuardSession{}, false, false
	cursorGuardResults = make(chan cursorGuardResult, 1)
	recordTools, toolbarState, recordCursor = recordingToolRuntime{}, recordingToolState{}, cursorReplacement{}
	hostWnd, barWnd, captureStarting, captureStopping = 0, 0, false, false
	t.Cleanup(func() {
		cursorGuard, cursorGuardStarting, cursorRecoveryNeeded, cursorGuardNextEpoch = guard, starting, recovery, epoch
		cursorGuardResults, cursorGuardLauncher, recordCursorAPI = results, launcher, api
		recordTools, toolbarState, recordCursor = tools, state, cursor
		hostWnd, barWnd, captureStarting, captureStopping = host, bar, captureStart, captureStop
	})
}

func TestGuardPreparationNeverBlocksToolThread(t *testing.T) {
	isolateGuardTest(t)
	entered, release := make(chan struct{}), make(chan struct{})
	cursorGuardLauncher = func(epoch uintptr, armed bool, target uintptr) cursorGuardResult {
		close(entered)
		<-release // Deliberately not ready until the test releases the child.
		return cursorGuardResult{}
	}
	returned := make(chan struct{})
	go func() { prepareCursorGuard(); close(returned) }()
	select {
	case <-returned:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("child startup blocked the tool thread")
	}
	<-entered
	if !cursorGuardStarting {
		close(release)
		t.Fatal("lost pending preparation state")
	}
	close(release)
	<-cursorGuardResults
	cursorGuardStarting = false
}

func TestLateGuardReadyCannotReenablePointerAfterStop(t *testing.T) {
	isolateGuardTest(t)
	f := &fakeCursorAPI{}
	api := f.operations(t)
	recordCursorAPI = func() cursorOperations { return api }
	entered, release := make(chan struct{}), make(chan struct{})
	cursorGuardLauncher = func(epoch uintptr, armed bool, target uintptr) cursorGuardResult {
		close(entered)
		<-release
		return cursorGuardResult{}
	}
	recordTools.active = true
	recordTools.pointerPending = true
	prepareCursorGuard()
	<-entered
	cleanupRecordingTools()
	if recordTools.pointerPending {
		close(release)
		t.Fatal("stop retained a pending hand request")
	}
	close(release)
	// Receive the actual result before exercising the UI completion callback.
	result := <-cursorGuardResults
	cursorGuardResults <- result
	finishCursorGuardPreparation()
	if f.replaceCount != 0 || recordCursor.active || recordTools.active {
		t.Fatal("late readiness reactivated a stopped recording")
	}
}

func TestGuardExitInvalidatesDeadSessionAfterRestoreFailure(t *testing.T) {
	isolateGuardTest(t)
	f := &fakeCursorAPI{armed: true, failRestore: true}
	api := f.operations(t)
	recordCursorAPI = func() cursorOperations { return api }
	recordCursor = cursorReplacement{active: true, dirty: true}
	for _, destination := range []*uintptr{&cursorGuard.armed, &cursorGuard.ready, &cursorGuard.process} {
		*destination = call(kernel32.NewProc("CreateEventW"), 0, 1, 0, 0)
		if *destination == 0 {
			t.Fatal("CreateEvent failed")
		}
	}
	cursorGuard.epoch, cursorGuard.isReady = 7, true
	armedForRecovery := make(chan bool, 1)
	cursorGuardLauncher = func(epoch uintptr, armed bool, target uintptr) cursorGuardResult {
		armedForRecovery <- armed
		return cursorGuardResult{}
	}
	handleCursorGuardExit(7)
	if cursorGuard.process != 0 || cursorGuard.armed != 0 || !cursorRecoveryNeeded || !recordCursor.dirty {
		t.Fatal("dead guard remained valid or dirty state was lost")
	}
	if !<-armedForRecovery {
		t.Fatal("replacement guard was not initially armed")
	}
	<-cursorGuardResults
	cursorGuardStarting = false
	f.failRestore = false
	if err := recordCursor.reset(api); err != nil {
		t.Fatal(err)
	}
	if recordCursor.dirty || f.armed {
		t.Fatal("recovery could not finish restoration")
	}
}

func TestGuardWaitRestoresOnlyForArmedParentExit(t *testing.T) {
	for _, armed := range []bool{false, true} {
		t.Run(map[bool]string{false: "unarmed", true: "armed"}[armed], func(t *testing.T) {
			var handles [3]uintptr
			for i := range handles {
				handles[i] = call(kernel32.NewProc("CreateEventW"), 0, 1, 0, 0)
				if handles[i] == 0 {
					t.Fatal("CreateEvent failed")
				}
				defer call(kernel32.NewProc("CloseHandle"), handles[i])
			}
			if armed {
				call(kernel32.NewProc("SetEvent"), handles[1])
			}
			var attempts atomic.Int32
			done := make(chan struct{})
			go func() {
				waitCursorGuard(handles[0], handles[1], handles[2], func() bool { return attempts.Add(1) >= 3 })
				close(done)
			}()
			if call(kernel32.NewProc("WaitForSingleObject"), handles[2], 1000) != 0 {
				call(kernel32.NewProc("SetEvent"), handles[0])
				<-done
				t.Fatal("ready handshake failed")
			}
			if attempts.Load() != 0 {
				t.Fatal("guard restored while parent was still alive")
			}
			call(kernel32.NewProc("SetEvent"), handles[0]) // A signaled wait handle models parent exit, without killing a desktop app.
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("guard did not finish after parent exit")
			}
			want := int32(0)
			if armed {
				want = 3
			}
			if attempts.Load() != want {
				t.Fatalf("restore attempts=%d want %d", attempts.Load(), want)
			}
		})
	}
}

func TestGuardLoadFailureDoesNotArmWatchdog(t *testing.T) {
	f := &fakeCursorAPI{}
	api := f.operations(t)
	api.load = func() uintptr { return 0 }
	var cursor cursorReplacement
	if cursor.apply(api) == nil || f.armed {
		t.Fatal("missing hand resource armed watchdog")
	}
	api.load = func() uintptr { return 99 }
	f.guardError = errors.New("not ready")
	if cursor.apply(api) == nil || f.replaceCount != 0 {
		t.Fatal("not-ready guard allowed mutation")
	}
}

func TestLateArmedGuardIsDisarmedAfterRecoveryAlreadySucceeded(t *testing.T) {
	isolateGuardTest(t)
	armed := call(kernel32.NewProc("CreateEventW"), 0, 1, 1, 0)
	if armed == 0 {
		t.Fatal("CreateEvent failed")
	}
	defer call(kernel32.NewProc("CloseHandle"), armed)
	// The child started with dirty=true; recovery finished before UI adoption.
	recordCursor = cursorReplacement{}
	cursorGuardResults <- cursorGuardResult{session: cursorGuardSession{armed: armed, epoch: 9}}
	finishCursorGuardPreparation()
	if call(kernel32.NewProc("WaitForSingleObject"), armed, 0) != 258 {
		t.Fatal("stale startup snapshot kept a clean recording armed")
	}
}

func TestGuardExecutableInheritedHandleHandshake(t *testing.T) {
	executable := os.Getenv("CLIPREC_G1_GUARD_EXE")
	if executable == "" {
		t.Skip("set CLIPREC_G1_GUARD_EXE to a freshly built ClipRec.exe for headless helper verification")
	}
	attributes := inheritableSecurityAttributes{Inherit: 1}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	var handles [3]uintptr
	for i := range handles {
		handles[i] = call(kernel32.NewProc("CreateEventW"), uintptr(unsafe.Pointer(&attributes)), 1, 0, 0)
		if handles[i] == 0 {
			t.Fatal("CreateEvent failed")
		}
		defer call(kernel32.NewProc("CloseHandle"), handles[i])
	}
	cmd := exec.Command(executable, "--cursor-guard", strconv.FormatUint(uint64(handles[0]), 10), strconv.FormatUint(uint64(handles[1]), 10), strconv.FormatUint(uint64(handles[2]), 10))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, AdditionalInheritedHandles: []syscall.Handle{syscall.Handle(handles[0]), syscall.Handle(handles[1]), syscall.Handle(handles[2])}}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	if call(kernel32.NewProc("WaitForSingleObject"), handles[2], 3000) != 0 {
		_ = cmd.Process.Kill()
		<-done
		t.Fatal("built helper failed inherited-handle ready handshake")
	}
	// armed remains UNSIGNALED: this actual executable smoke test cannot
	// change or restore any system cursor and never opens a desktop window.
	call(kernel32.NewProc("SetEvent"), handles[0])
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		t.Fatal("headless helper failed to exit")
	}
}
