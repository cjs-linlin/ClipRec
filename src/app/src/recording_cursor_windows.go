//go:build windows

package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
	"unsafe"
)

const cursorRecoveryTimer = 3

var recordCursor cursorReplacement

type cursorGuardSession struct {
	armed, ready, process uintptr
	epoch                 uintptr
	isReady               bool
}

type cursorGuardResult struct {
	session cursorGuardSession
	err     error
}

var cursorGuard cursorGuardSession
var cursorGuardStarting, cursorRecoveryNeeded bool
var cursorGuardNextEpoch uintptr
var cursorGuardResults = make(chan cursorGuardResult, 1)
var cursorGuardLauncher = launchCursorGuard
var recordCursorAPI = nativeCursorOperations

func restoreDefaultCursors() bool {
	for attempt := 0; attempt < 3; attempt++ {
		if call(user32.NewProc("SystemParametersInfoW"), 0x0057, 0, 0, 0) != 0 {
			return true
		} // SPI_SETCURSORS
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

func nativeCursorOperations() cursorOperations {
	return cursorOperations{
		arm: func() error {
			if !cursorGuard.isReady || cursorGuard.process == 0 || call(kernel32.NewProc("WaitForSingleObject"), cursorGuard.process, 0) != 258 {
				return fmt.Errorf("光标恢复守护不可用；未切换手掌")
			}
			if call(kernel32.NewProc("SetEvent"), cursorGuard.armed) == 0 {
				return fmt.Errorf("无法启用光标恢复守护")
			}
			return nil
		},
		disarm: func() {
			if cursorGuard.armed != 0 {
				call(kernel32.NewProc("ResetEvent"), cursorGuard.armed)
			}
		},
		load: func() uintptr { return call(pLoadCursor, 0, 32649) },
		copy: func(cursor uintptr) uintptr { return call(user32.NewProc("CopyIcon"), cursor) },
		replace: func(cursor uintptr, id uint32) bool {
			return call(user32.NewProc("SetSystemCursor"), cursor, uintptr(id)) != 0
		},
		restore: restoreDefaultCursors,
	}
}

// Never wait for a child on the low-level hook's UI thread. A slow startup
// would stop its message pump and Windows could silently uninstall the hooks.
func prepareCursorGuard() {
	if cursorGuardStarting || cursorGuard.process != 0 {
		return
	}
	cursorGuardStarting = true
	cursorGuardNextEpoch++
	epoch, dirty, target := cursorGuardNextEpoch, recordCursor.dirty, hostWnd
	launcher := cursorGuardLauncher
	go func() {
		result := launcher(epoch, dirty, target)
		cursorGuardResults <- result
		call(pPostMessage, target, WM_CURSOR_GUARD_READY, 0, 0)
	}()
}

type inheritableSecurityAttributes struct {
	Length     uint32
	Descriptor uintptr
	Inherit    int32
}

// Inherited wait/event handles survive the parent even if it dies before
// the helper's first Go instruction. There is no PID reuse or named-event gap.
func launchCursorGuard(epoch uintptr, initiallyArmed bool, target uintptr) cursorGuardResult {
	result := cursorGuardResult{session: cursorGuardSession{epoch: epoch}}
	session := &result.session
	attributes := inheritableSecurityAttributes{Inherit: 1}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	initial := uintptr(0)
	if initiallyArmed {
		initial = 1
	}
	session.armed = call(kernel32.NewProc("CreateEventW"), uintptr(unsafe.Pointer(&attributes)), 1, initial, 0)
	session.ready = call(kernel32.NewProc("CreateEventW"), uintptr(unsafe.Pointer(&attributes)), 1, 0, 0)
	parent := call(kernel32.NewProc("OpenProcess"), 0x00100000, 1, uintptr(os.Getpid()))
	if parent != 0 {
		defer call(kernel32.NewProc("CloseHandle"), parent)
	}
	fail := func(err error) cursorGuardResult {
		closeGuardSession(*session)
		return cursorGuardResult{err: err}
	}
	if session.armed == 0 || session.ready == 0 || parent == 0 {
		return fail(fmt.Errorf("无法创建光标恢复句柄"))
	}
	executable, err := os.Executable()
	if err != nil {
		return fail(err)
	}
	cmd := exec.Command(executable, "--cursor-guard", strconv.FormatUint(uint64(parent), 10), strconv.FormatUint(uint64(session.armed), 10), strconv.FormatUint(uint64(session.ready), 10))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, AdditionalInheritedHandles: []syscall.Handle{syscall.Handle(parent), syscall.Handle(session.armed), syscall.Handle(session.ready)}}
	if err := cmd.Start(); err != nil {
		return fail(fmt.Errorf("无法启动光标恢复守护：%w", err))
	}
	session.process = call(kernel32.NewProc("OpenProcess"), 0x00100000, 0, uintptr(cmd.Process.Pid))
	armed := session.armed
	go func() {
		if err := cmd.Wait(); err != nil {
			log.Printf("cursor guard: %v", err)
		}
		call(pPostMessage, target, WM_CURSOR_GUARD_EXIT, epoch, armed)
	}()
	if session.process == 0 {
		return fail(fmt.Errorf("无法监控光标恢复守护"))
	}
	session.isReady = call(kernel32.NewProc("WaitForSingleObject"), session.ready, 5000) == 0
	if !session.isReady {
		// Keep the inherited armed helper alive, especially during recovery.
		// The UI timer polls readiness without ever blocking the hook thread.
		result.err = fmt.Errorf("光标恢复守护启动较慢，仍在等待")
	}
	return result
}

func finishCursorGuardPreparation() {
	var result cursorGuardResult
	select {
	case result = <-cursorGuardResults:
	default:
		return
	}
	cursorGuardStarting = false
	cursorGuard = result.session
	// Recovery can succeed while the child is still starting. Reconcile its
	// inherited snapshot with the current state before accepting the session.
	if cursorGuard.armed != 0 {
		operation := kernel32.NewProc("ResetEvent")
		if recordCursor.dirty {
			operation = kernel32.NewProc("SetEvent")
		}
		if call(operation, cursorGuard.armed) == 0 {
			log.Print("cursor guard arming reconciliation failed")
			cursorRecoveryNeeded = recordCursor.dirty
		}
	}
	if result.err != nil {
		log.Printf("cursor guard preparation: %v", result.err)
		if cursorGuard.process == 0 {
			recordTools.handPending = false
			if !cursorRecoveryNeeded {
				msgbox(result.err.Error())
			}
		}
	}
	pumpCursorRecovery()
}

func pumpCursorRecovery() {
	if cursorGuard.process != 0 {
		if call(kernel32.NewProc("WaitForSingleObject"), cursorGuard.process, 0) != 258 {
			handleCursorGuardExit(cursorGuard.epoch)
			return
		}
		if !cursorGuard.isReady {
			cursorGuard.isReady = call(kernel32.NewProc("WaitForSingleObject"), cursorGuard.ready, 0) == 0
		}
	}
	if cursorRecoveryNeeded {
		if err := recordCursor.reset(recordCursorAPI()); err == nil {
			cursorRecoveryNeeded = false
			toolbarState.pointer = pointerMouse
		} else if cursorGuard.process == 0 {
			prepareCursorGuard()
		}
	}
	if cursorGuard.isReady && !cursorRecoveryNeeded && recordTools.handPending {
		recordTools.handPending = false
		if recordTools.active && !captureStarting && !captureStopping {
			if err := recordCursor.hand(recordCursorAPI()); err != nil {
				if recordCursor.dirty {
					cursorRecoveryNeeded = true
				}
				msgbox(err.Error())
			} else {
				toolbarState.pointer = pointerHand
			}
		}
	}
	setCursorRecoveryTimer(cursorRecoveryNeeded || (recordTools.handPending && cursorGuard.process != 0 && !cursorGuard.isReady))
	refreshRecordingTools()
}

func handleCursorGuardExit(epoch uintptr) {
	if cursorGuard.process == 0 || cursorGuard.epoch != epoch {
		return
	}
	err := recordCursor.reset(recordCursorAPI())
	// A dead child is never represented by non-zero old event handles.
	closeCursorGuardHandles()
	if err != nil {
		cursorRecoveryNeeded = true
		log.Printf("cursor guard exited; retrying restore: %v", err)
		prepareCursorGuard() // New child inherits an initially armed event.
		setCursorRecoveryTimer(true)
	} else {
		cursorRecoveryNeeded = false
		recordTools.handPending = false
		toolbarState.pointer = pointerMouse
	}
	refreshRecordingTools()
}

func setCursorRecoveryTimer(enabled bool) {
	if hostWnd == 0 {
		return
	}
	if enabled {
		call(pSetTimer, hostWnd, cursorRecoveryTimer, 250, 0)
	} else {
		call(pKillTimer, hostWnd, cursorRecoveryTimer)
	}
}

func runCursorGuard(args []string) {
	var handles [3]uintptr
	for i := range handles {
		value, err := strconv.ParseUint(args[i], 10, 64)
		if err != nil || value == 0 {
			return
		}
		handles[i] = uintptr(value)
		defer call(kernel32.NewProc("CloseHandle"), handles[i])
	}
	waitCursorGuard(handles[0], handles[1], handles[2], restoreDefaultCursors)
}

func waitCursorGuard(parent, armed, ready uintptr, restore func() bool) {
	if call(kernel32.NewProc("SetEvent"), ready) == 0 {
		return
	}
	if call(kernel32.NewProc("WaitForSingleObject"), parent, 0xffffffff) != 0 {
		return
	}
	if call(kernel32.NewProc("WaitForSingleObject"), armed, 0) == 0 {
		for attempt := 0; attempt < 10; attempt++ {
			if restore() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
}

func closeGuardSession(session cursorGuardSession) {
	for _, handle := range []uintptr{session.armed, session.ready, session.process} {
		if handle != 0 {
			call(kernel32.NewProc("CloseHandle"), handle)
		}
	}
}

func closeCursorGuardHandles() { closeGuardSession(cursorGuard); cursorGuard = cursorGuardSession{} }
