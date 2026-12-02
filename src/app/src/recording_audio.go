package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"os"
	"time"
)

type recordingAudioSettings struct {
	Mic        string `json:"mic"`
	MicMode    string `json:"micMode"`
	System     string `json:"system"`
	SystemMode string `json:"systemMode"`
}

func loadRecordingAudioSettings(path string) (recordingAudioSettings, error) {
	s := recordingAudioSettings{SystemMode: "loopback", MicMode: "off"}
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	s = recordingAudioSettings{}
	if err = json.Unmarshal(b, &s); err != nil {
		return s, err
	}
	if s.SystemMode == "" {
		s.SystemMode = "off"
		if s.System != "" {
			s.SystemMode = "device"
		}
	}
	if s.MicMode == "" {
		s.MicMode = "off"
		if s.Mic != "" {
			s.MicMode = "device"
		}
	}
	switch s.MicMode {
	case "off", "default":
	case "device":
		if s.Mic == "" {
			return s, errors.New("麦克风设备未指定，请重新设置录音")
		}
	default:
		return s, errors.New("麦克风设置无效，请重新设置录音")
	}
	switch s.SystemMode {
	case "loopback", "off":
	case "device":
		if s.System == "" {
			return s, errors.New("系统声音设备未指定，请重新设置录音")
		}
	default:
		return s, errors.New("系统声音设置无效，请重新设置录音")
	}
	return s, nil
}

type recordingAudioSource uint8

const (
	recordingAudioSystem recordingAudioSource = iota
	recordingAudioMicrophone
)

func (s recordingAudioSource) label() string {
	if s == recordingAudioMicrophone {
		return "麦克风"
	}
	return "系统声音"
}
func (s recordingAudioSource) kind() string {
	if s == recordingAudioMicrophone {
		return "microphone"
	}
	return "system"
}

func (s recordingAudioSettings) dshowDevices() []string {
	var devices []string
	if s.MicMode == "device" {
		devices = append(devices, s.Mic)
	}
	if s.SystemMode == "device" && (len(devices) == 0 || s.System != devices[0]) {
		devices = append(devices, s.System)
	}
	return devices
}
func (s recordingAudioSource) dataFlow() uintptr {
	if s == recordingAudioMicrophone {
		return 1
	}
	return 0
}
func (s recordingAudioSource) streamFlags() uintptr {
	if s == recordingAudioMicrophone {
		return 0
	}
	return 0x20000
}

type recordingAudioStats struct {
	Packets, Frames, SilentFrames, NonzeroSamples uint64
	Samples                                       uint64
	Peak                                          float64
	SumSquares                                    float64
}

func (s recordingAudioStats) rms() float64 {
	if s.Samples == 0 {
		return 0
	}
	return math.Sqrt(s.SumSquares / float64(s.Samples))
}

func (s *recordingAudioStats) observe(f recordingAudioFormat, data []byte, frames uint32, flags uint32) {
	s.Packets++
	s.Frames += uint64(frames)
	s.Samples += uint64(frames) * uint64(f.Channels)
	if flags&2 != 0 {
		s.SilentFrames += uint64(frames)
		return
	}
	width := f.ContainerBits / 8
	for i := 0; i+width <= len(data); i += width {
		var v float64
		if f.Float {
			if width == 4 {
				v = float64(math.Float32frombits(binary.LittleEndian.Uint32(data[i:])))
			} else {
				v = math.Float64frombits(binary.LittleEndian.Uint64(data[i:]))
			}
		} else {
			switch width {
			case 1:
				v = float64(int(data[i])-128) / 128
			case 2:
				v = float64(int16(binary.LittleEndian.Uint16(data[i:]))) / 32768
			case 3:
				n := int32(data[i]) | int32(data[i+1])<<8 | int32(data[i+2])<<16
				n = n << 8 >> 8
				v = float64(n) / 8388608
			case 4:
				v = float64(int32(binary.LittleEndian.Uint32(data[i:]))) / 2147483648
			}
		}
		if v != 0 && !math.IsNaN(v) {
			s.NonzeroSamples++
		}
		if p := math.Abs(v); p > s.Peak && !math.IsInf(p, 0) {
			s.Peak = p
		}
		if !math.IsNaN(v) && !math.IsInf(v, 0) {
			s.SumSquares += v * v
		}
	}
}

// Retain the exact interleaved mix format; conversion belongs only to FFmpeg.
type recordingAudioFormat struct {
	Rate, Channels, ContainerBits, ValidBits, BlockAlign int
	ChannelMask                                          uint32
	Float                                                bool
}

func parseRecordingAudioFormat(b []byte) (recordingAudioFormat, error) {
	f := recordingAudioFormat{}
	if len(b) < 18 {
		return f, errors.New("音频格式长度不足")
	}
	u16 := func(n int) int { return int(binary.LittleEndian.Uint16(b[n:])) }
	tag := u16(0)
	f.Channels, f.Rate, f.BlockAlign, f.ContainerBits = u16(2), int(binary.LittleEndian.Uint32(b[4:])), u16(12), u16(14)
	f.ValidBits = f.ContainerBits
	switch tag {
	case 1, 3:
		f.Float = tag == 3
	case 0xfffe:
		if u16(16) < 22 || len(b) < 40 {
			return f, errors.New("扩展音频格式长度不足")
		}
		f.ValidBits, f.ChannelMask = u16(18), binary.LittleEndian.Uint32(b[20:])
		// KSDATAFORMAT_SUBTYPE_PCM / IEEE_FLOAT, including all GUID bytes.
		guid := b[24:40]
		tail := []byte{0, 0, 0, 0, 0x10, 0, 0x80, 0, 0, 0xaa, 0, 0x38, 0x9b, 0x71}
		if (guid[0] != 1 && guid[0] != 3) || string(guid[2:]) != string(tail) || guid[1] != 0 {
			return f, errors.New("不支持的扩展音频子格式")
		}
		f.Float = guid[0] == 3
	default:
		return f, fmt.Errorf("不支持的音频格式 %d", tag)
	}
	if f.Rate < 8000 || f.Rate > 384000 || f.Channels < 1 || f.Channels > 8 || f.ContainerBits < 8 || f.ContainerBits > 64 || f.ContainerBits%8 != 0 || f.BlockAlign != f.Channels*f.ContainerBits/8 || f.ValidBits <= 0 || f.ValidBits > f.ContainerBits || uint64(binary.LittleEndian.Uint32(b[8:])) != uint64(f.Rate*f.BlockAlign) {
		return f, errors.New("音频格式参数或对齐无效")
	}
	if f.Float && (f.ContainerBits != 32 && f.ContainerBits != 64 || f.ValidBits != f.ContainerBits) {
		return f, errors.New("不支持的浮点音频位数")
	}
	if !f.Float && f.ContainerBits != 8 && f.ContainerBits != 16 && f.ContainerBits != 24 && f.ContainerBits != 32 {
		return f, errors.New("不支持的PCM容器位数")
	}
	if f.ChannelMask != 0 && (bits.OnesCount32(f.ChannelMask) != f.Channels || f.ChannelMask & ^uint32(0x3ffff) != 0) {
		return f, errors.New("音频扬声器布局无效")
	}
	if f.Channels > 2 && f.ChannelMask == 0 {
		return f, errors.New("无法确定多声道扬声器布局")
	}
	return f, nil
}

func (f recordingAudioFormat) rawName() string {
	if f.Float {
		return fmt.Sprintf("f%dle", f.ContainerBits)
	}
	if f.ContainerBits == 8 {
		return "u8"
	}
	return fmt.Sprintf("s%dle", f.ContainerBits)
}

func (f recordingAudioFormat) silence(w io.Writer, frames int64) error {
	if frames < 0 || frames > math.MaxInt64/int64(f.BlockAlign) {
		return errors.New("音频静音长度溢出")
	}
	b := make([]byte, 16384/f.BlockAlign*f.BlockAlign)
	if !f.Float && f.ContainerBits == 8 {
		for i := range b {
			b[i] = 0x80
		}
	}
	left := frames * int64(f.BlockAlign)
	for left > 0 {
		n := min(left, int64(len(b)))
		written, err := w.Write(b[:int(n)])
		if err != nil {
			return err
		}
		if written != int(n) {
			return io.ErrShortWrite
		}
		left -= n
	}
	return nil
}

// QPC from GetBuffer is already in 100ns units. Device positions provide a
// single sample lattice, so timestamp rounding never adds/removes each packet.
type recordingAudioTimeline struct {
	format                      recordingAudioFormat
	origin100ns                 int64
	frames                      int64
	firstDevice, nextDevice     uint64
	firstFrame                  int64
	lastStamp, lastPacketFrames int64
	seen                        bool
}

func audioFrames100ns(delta int64, rate int) (int64, error) {
	if rate <= 0 || rate > 384000 {
		return 0, errors.New("音频采样率无效")
	}
	whole, remainder := delta/10000000, delta%10000000
	if whole > math.MaxInt64/int64(rate) || whole < math.MinInt64/int64(rate) {
		return 0, errors.New("音频时间戳溢出")
	}
	x := remainder * int64(rate)
	base := whole * int64(rate)
	var fraction int64
	if x >= 0 {
		fraction = (x + 5000000) / 10000000
	} else {
		fraction = -((-x + 5000000) / 10000000)
	}
	if fraction > 0 && base > math.MaxInt64-fraction || fraction < 0 && base < math.MinInt64-fraction {
		return 0, errors.New("音频时间戳溢出")
	}
	return base + fraction, nil
}

func (t *recordingAudioTimeline) packet(w io.Writer, data []byte, frames uint32, device, qpc uint64, flags uint32) error {
	if frames == 0 {
		return nil
	}
	if qpc > math.MaxInt64 || flags&4 != 0 {
		return errors.New("系统声音时间戳不可用")
	}
	n := uint64(frames) * uint64(t.format.BlockAlign)
	if n > uint64(math.MaxInt) || flags&2 == 0 && uint64(len(data)) != n {
		return errors.New("音频包长度无效")
	}
	stamp, err := audioFrames100ns(int64(qpc)-t.origin100ns, t.format.Rate)
	if err != nil {
		return err
	}
	var target int64
	wasSeen := t.seen
	if !t.seen {
		t.firstDevice, t.nextDevice, t.firstFrame, t.seen = device, device, stamp, true
	}
	if device < t.nextDevice || device-t.firstDevice > math.MaxInt64 {
		return errors.New("系统声音设备位置倒退")
	}
	deltaDevice := int64(device - t.firstDevice)
	if t.firstFrame > math.MaxInt64-deltaDevice {
		return errors.New("音频设备位置溢出")
	}
	target = t.firstFrame + deltaDevice
	// A no-packet interval must remain silence. Some drivers resume their sample
	// counter after silence; start a new epoch only on a real discontinuity/gap.
	// A resumed endpoint can keep a contiguous device counter without raising
	// DISCONTINUITY. An abrupt inter-packet QPC gap is separate evidence; slow
	// cumulative drift never repeatedly resets the sample lattice.
	qpcGap := wasSeen && stamp-t.lastStamp-t.lastPacketFrames > int64(t.format.Rate)/500
	if (flags&1 != 0 || device > t.nextDevice || qpcGap) && stamp > target+int64(t.format.Rate)/500 {
		t.firstFrame, t.firstDevice, target = stamp, device, stamp
	}
	if target-stamp > int64(t.format.Rate)/20 || stamp-target > int64(t.format.Rate)/20 {
		return errors.New("系统声音时钟偏离，录制已停止")
	}
	if target > t.frames {
		if err = t.format.silence(w, target-t.frames); err != nil {
			return err
		}
		t.frames = target
	}
	trim := max(int64(0), t.frames-target)
	if trim < int64(frames) {
		count := int64(frames) - trim
		if flags&2 != 0 {
			err = t.format.silence(w, count)
		} else {
			chunk := data[int(trim)*t.format.BlockAlign:]
			var written int
			written, err = w.Write(chunk)
			if err == nil && written != len(chunk) {
				err = io.ErrShortWrite
			}
		}
		if err != nil {
			return err
		}
		t.frames += count
	}
	if device > math.MaxUint64-uint64(frames) {
		return errors.New("音频设备位置溢出")
	}
	t.nextDevice = device + uint64(frames)
	t.lastStamp, t.lastPacketFrames = stamp, int64(frames)
	return nil
}

type recordingAudioAnchor struct {
	at       time.Time
	qpc100ns int64
}

func (a recordingAudioAnchor) videoOffset(firstUTC time.Time, end time.Time) (time.Duration, error) {
	if err := validateRecordingAudioWall(end.UnixNano()-a.at.UnixNano(), end.Sub(a.at)); err != nil {
		return 0, err
	}
	if firstUTC.Sub(a.at).Abs() > time.Minute {
		return 0, errors.New("声音与视频首帧时钟无法对齐")
	}
	return firstUTC.Sub(a.at), nil
}

func validateRecordingAudioWall(wallNanos int64, elapsed time.Duration) error {
	if (time.Duration(wallNanos) - elapsed).Abs() > 5*time.Millisecond {
		return errors.New("系统时间发生变化，无法可靠对齐声音")
	}
	return nil
}

type recordingAudioContextWriter struct {
	ctx    context.Context
	writer io.Writer
}

func (w recordingAudioContextWriter) Write(b []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.writer.Write(b)
}
