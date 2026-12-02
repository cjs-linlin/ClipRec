package main

import "fmt"

// SetSystemCursor consumes each cursor handle. All replacements receive a
// distinct owned copy; the shared LoadCursor handle is never passed to it.
var systemCursorIDs = []uint32{32512, 32513, 32514, 32515, 32516, 32642, 32643, 32644, 32645, 32646, 32648, 32649, 32650}

type cursorOperations struct {
	arm     func() error
	disarm  func()
	load    func() uintptr
	release func(uintptr)
	copy    func(uintptr) uintptr
	replace func(uintptr, uint32) bool
	restore func() bool
}

type cursorReplacement struct {
	active bool
	dirty  bool
}

func (c *cursorReplacement) apply(api cursorOperations) error {
	if c.active {
		return api.arm() // An active pointer must still have a live watchdog.
	}
	source := api.load()
	if source == 0 {
		return fmt.Errorf("无法创建录制指针")
	}
	if api.release != nil {
		defer api.release(source)
	}
	if err := api.arm(); err != nil {
		return err
	}
	c.dirty = true // Guard must be armed before the first system mutation.
	for _, id := range systemCursorIDs {
		owned := api.copy(source)
		if owned == 0 {
			_ = c.reset(api)
			return fmt.Errorf("复制录制指针失败，已请求恢复原光标")
		}
		if !api.replace(owned, id) {
			// Windows documents the argument as consumed by SetSystemCursor;
			// do not destroy it a second time, including on an API failure.
			_ = c.reset(api)
			return fmt.Errorf("替换录制指针失败，已请求恢复原光标")
		}
	}
	c.active = true
	return nil
}

func (c *cursorReplacement) reset(api cursorOperations) error {
	if !c.dirty {
		return nil
	}
	if !api.restore() {
		// Leave the guard armed so an abnormal exit can still restore cursors.
		return fmt.Errorf("系统光标恢复失败；退出守护仍保持启用")
	}
	c.active, c.dirty = false, false
	api.disarm()
	return nil
}
