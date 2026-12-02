//go:build windows && amd64

package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

type recordingAudioGUID struct {
	A    uint32
	B, C uint16
	D    [8]byte
}

var (
	raOle             = syscall.NewLazyDLL("ole32.dll")
	raInit            = raOle.NewProc("CoInitializeEx")
	raUninit          = raOle.NewProc("CoUninitialize")
	raCreate          = raOle.NewProc("CoCreateInstance")
	raFree            = raOle.NewProc("CoTaskMemFree")
	raQPC             = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryPerformanceCounter")
	raQPF             = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryPerformanceFrequency")
	raEnumeratorClass = recordingAudioGUID{0xbcde0395, 0xe52f, 0x467c, [8]byte{0x8e, 0x3d, 0xc4, 0x57, 0x92, 0x91, 0x69, 0x2e}}
	raEnumeratorID    = recordingAudioGUID{0xa95664d2, 0x9614, 0x4f35, [8]byte{0xa7, 0x46, 0xde, 0x8d, 0xb6, 0x36, 0x17, 0xe6}}
	raClientID        = recordingAudioGUID{0x1cb9ad4c, 0xdbfa, 0x4c32, [8]byte{0xb1, 0x78, 0xc2, 0xf5, 0x68, 0xa7, 0x03, 0xb2}}
	raCaptureID       = recordingAudioGUID{0xc8adbd64, 0xe71e, 0x48a0, [8]byte{0xa4, 0xde, 0x18, 0x5c, 0x39, 0x5c, 0xd3, 0x17}}
)

type raObject struct{ vt *[16]uintptr }

//go:uintptrescapes
func raCall(o *raObject, slot int, args ...uintptr) uintptr {
	a := append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)
	r, _, _ := syscall.SyscallN(o.vt[slot], a...)
	runtime.KeepAlive(o)
	return r
}
func raError(hr uintptr, step string) error {
	if int32(uint32(hr)) < 0 {
		return fmt.Errorf("音频%s失败 (0x%08X)", step, uint32(hr))
	}
	return nil
}

// Entire lifetime of every COM object is confined to one locked owner thread.
type raOwner struct {
	enumerator, device, client, capture *raObject
	initialized, started                bool
	id                                  string
	format                              recordingAudioFormat
	source                              recordingAudioSource
	stats                               recordingAudioStats
}

func (o *raOwner) close() {
	if o.started {
		_ = raCall(o.client, 11)
		o.started = false
	}
	for _, v := range []*raObject{o.capture, o.client, o.device, o.enumerator} {
		if v != nil {
			raCall(v, 2)
		}
	}
	if o.initialized {
		raUninit.Call()
	}
}

func raDeviceID(device *raObject) (string, error) {
	var ptr *uint16
	if err := raError(raCall(device, 5, uintptr(unsafe.Pointer(&ptr))), "读取设备"); err != nil {
		return "", err
	}
	if ptr == nil {
		return "", errors.New("音频设备标识为空")
	}
	defer raFree.Call(uintptr(unsafe.Pointer(ptr)))
	chars := unsafe.Slice(ptr, 32768)
	for i, v := range chars {
		if v == 0 {
			return syscall.UTF16ToString(chars[:i]), nil
		}
	}
	return "", errors.New("音频设备标识过长")
}

func (o *raOwner) open() error {
	hr, _, _ := raInit.Call(0, 2) // STA: also supports the first-use IAudioClient rule on Windows 8.
	if err := raError(hr, "初始化"); err != nil {
		return err
	}
	o.initialized = true
	hr, _, _ = raCreate.Call(uintptr(unsafe.Pointer(&raEnumeratorClass)), 0, 23, uintptr(unsafe.Pointer(&raEnumeratorID)), uintptr(unsafe.Pointer(&o.enumerator)))
	if err := raError(hr, "枚举设备"); err != nil {
		return err
	}
	if err := raError(raCall(o.enumerator, 4, o.source.dataFlow(), 1, uintptr(unsafe.Pointer(&o.device))), "获取默认音频设备"); err != nil {
		return err
	} // eRender/eMultimedia
	var err error
	if o.id, err = raDeviceID(o.device); err != nil {
		return err
	}
	if err = raError(raCall(o.device, 3, uintptr(unsafe.Pointer(&raClientID)), 23, 0, uintptr(unsafe.Pointer(&o.client))), "打开设备"); err != nil {
		return err
	}
	var formatPointer unsafe.Pointer
	if err = raError(raCall(o.client, 8, uintptr(unsafe.Pointer(&formatPointer))), "读取格式"); err != nil {
		return err
	}
	if formatPointer == nil {
		return errors.New("音频格式为空")
	}
	defer raFree.Call(uintptr(formatPointer))
	// WAVEFORMATEX is packed, so read bytes rather than a Go padded struct.
	base := unsafe.Slice((*byte)(formatPointer), 18)
	size := 18
	if base[0] == 0xfe && base[1] == 0xff {
		if binary.LittleEndian.Uint16(base[16:]) < 22 {
			return errors.New("扩展音频格式长度不足")
		}
		size = 40
	}
	if o.format, err = parseRecordingAudioFormat(unsafe.Slice((*byte)(formatPointer), size)); err != nil {
		return err
	}
	if err = raError(raCall(o.client, 3, 0, o.source.streamFlags(), 1000000, 0, uintptr(formatPointer), 0), "初始化声音采集"); err != nil {
		return err
	}
	return raError(raCall(o.client, 14, uintptr(unsafe.Pointer(&raCaptureID)), uintptr(unsafe.Pointer(&o.capture))), "打开声音缓冲")
}

func raSampleAnchor() (recordingAudioAnchor, error) {
	var frequency, ticks int64
	r, _, _ := raQPF.Call(uintptr(unsafe.Pointer(&frequency)))
	if r == 0 || frequency <= 0 || frequency > math.MaxInt64/10000000 {
		return recordingAudioAnchor{}, errors.New("系统高精度时钟不可用")
	}
	before := time.Now()
	r, _, _ = raQPC.Call(uintptr(unsafe.Pointer(&ticks)))
	after := time.Now()
	if r == 0 || ticks < 0 || ticks/frequency > math.MaxInt64/10000000 {
		return recordingAudioAnchor{}, errors.New("系统高精度时钟读数无效")
	}
	return recordingAudioAnchor{at: before.Add(after.Sub(before) / 2), qpc100ns: ticks/frequency*10000000 + ticks%frequency*10000000/frequency}, nil
}

func (o *raOwner) checkEndpoint() error {
	var current *raObject
	if err := raError(raCall(o.enumerator, 4, o.source.dataFlow(), 1, uintptr(unsafe.Pointer(&current))), "检查音频设备"); err != nil {
		return err
	}
	defer raCall(current, 2)
	id, err := raDeviceID(current)
	if err != nil {
		return err
	}
	if id != o.id {
		return fmt.Errorf("%s设备已切换，录制已停止；请重新开始录制", o.source.label())
	}
	return nil
}

func (o *raOwner) drain(ctx context.Context, file *os.File, timeline *recordingAudioTimeline) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var size uint32
		if err := raError(raCall(o.capture, 5, uintptr(unsafe.Pointer(&size))), "检查声音缓冲"); err != nil {
			return err
		}
		if size == 0 {
			return nil
		}
		var ptr *byte
		var frames, flags uint32
		var device, qpc uint64
		if err := raError(raCall(o.capture, 3, uintptr(unsafe.Pointer(&ptr)), uintptr(unsafe.Pointer(&frames)), uintptr(unsafe.Pointer(&flags)), uintptr(unsafe.Pointer(&device)), uintptr(unsafe.Pointer(&qpc))), "读取声音"); err != nil {
			return err
		}
		var data []byte
		length := uint64(frames) * uint64(o.format.BlockAlign)
		var copyErr error
		if frames > 0 && flags&2 == 0 {
			if ptr == nil || length > 64*1024*1024 {
				copyErr = errors.New("声音缓冲长度无效")
			} else {
				data = append([]byte(nil), unsafe.Slice(ptr, int(length))...)
			}
		}
		// The borrowed buffer is never retained across disk I/O (or errors).
		if err := raError(raCall(o.capture, 4, uintptr(frames)), "释放声音缓冲"); err != nil {
			return err
		}
		if copyErr != nil {
			return copyErr
		}
		o.stats.observe(o.format, data, frames, flags)
		if err := timeline.packet(recordingAudioContextWriter{ctx, file}, data, frames, device, qpc, flags); err != nil {
			return err
		}
	}
}

type recordingAudioCapture struct {
	path          string
	format        recordingAudioFormat
	anchor        recordingAudioAnchor
	stop          chan struct{}
	done          chan struct{}
	stopOnce      sync.Once
	err           error // published by close(done)
	owned         bool
	recoveryOwned bool
	source        recordingAudioSource
	endpointID    string
	stats         recordingAudioStats
}

func startRecordingAudio(ctx context.Context, path string) (*recordingAudioCapture, error) {
	return startRecordingAudioSource(ctx, path, recordingAudioSystem)
}

func startRecordingAudioSource(ctx context.Context, path string, source recordingAudioSource) (*recordingAudioCapture, error) {
	a := &recordingAudioCapture{path: path, stop: make(chan struct{}), done: make(chan struct{}), source: source}
	ready := make(chan error, 1)
	go a.run(ctx, ready)
	err := <-ready
	if err != nil {
		<-a.done
		return a, err
	}
	return a, nil
}

func (a *recordingAudioCapture) requestStop() { a.stopOnce.Do(func() { close(a.stop) }) }

func (a *recordingAudioCapture) run(ctx context.Context, ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(a.done)
	owner := &raOwner{source: a.source}
	defer owner.close()
	defer func() { a.stats = owner.stats }()
	if err := ctx.Err(); err != nil {
		a.err = err
		ready <- err
		return
	}
	if err := owner.open(); err != nil {
		a.err = err
		ready <- err
		return
	}
	a.format = owner.format
	a.endpointID = owner.id
	file, err := os.OpenFile(a.path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		a.err = err
		ready <- err
		return
	}
	a.owned = true
	defer func() { a.err = errors.Join(a.err, file.Close()) }()
	if err = ctx.Err(); err == nil {
		a.anchor, err = raSampleAnchor()
	}
	if err == nil {
		err = raError(raCall(owner.client, 10), "开始采集")
	}
	if err != nil {
		a.err = err
		ready <- err
		return
	}
	owner.started = true
	ready <- nil
	timeline := &recordingAudioTimeline{format: a.format, origin100ns: a.anchor.qpc100ns}
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	check := time.NewTicker(250 * time.Millisecond)
	defer check.Stop()
	for {
		select {
		case <-ctx.Done():
			a.err = ctx.Err()
			return
		case <-a.stop:
			if err = raError(raCall(owner.client, 11), "结束采集"); err == nil {
				owner.started = false
				err = owner.drain(ctx, file, timeline)
			}
			if err == nil {
				if timeline.frames == 0 {
					err = a.format.silence(file, 1)
				}
			}
			if err == nil {
				err = file.Sync()
			}
			a.err = err
			return
		case <-check.C:
			now := time.Now()
			if err = validateRecordingAudioWall(now.UnixNano()-a.anchor.at.UnixNano(), now.Sub(a.anchor.at)); err != nil {
				a.err = err
				return
			}
			if err = owner.checkEndpoint(); err != nil {
				a.err = err
				return
			}
		case <-tick.C:
			if err = owner.drain(ctx, file, timeline); err != nil {
				a.err = err
				return
			}
		}
	}
}

// This feasibility check initializes loopback format only: it never calls Start,
// reads packets, creates a raw file, or records any actual sound.
func probeRecordingAudioFormat(sources ...recordingAudioSource) (recordingAudioFormat, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	o := &raOwner{}
	if len(sources) > 0 {
		o.source = sources[0]
	}
	defer o.close()
	err := o.open()
	return o.format, err
}
