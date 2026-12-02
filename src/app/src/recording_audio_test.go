package main

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRecordingAudioConfigCompatibility(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audio.json")
	s, err := loadRecordingAudioSettings(path)
	if err != nil || s.SystemMode != "loopback" || s.Mic != "" {
		t.Fatalf("absent config: %+v %v", s, err)
	}
	for _, c := range []struct {
		json, mode string
		fail       bool
	}{
		{`{}`, "off", false}, {`{"mic":"M","system":""}`, "off", false}, {`{"system":"Stereo Mix"}`, "device", false},
		{`{"systemMode":"off","system":"old"}`, "off", false}, {`{"systemMode":"loopback"}`, "loopback", false},
		{`{"systemMode":"device"}`, "", true}, {`{"systemMode":"unknown"}`, "", true}, {`{bad`, "", true},
	} {
		if err = os.WriteFile(path, []byte(c.json), 0600); err != nil {
			t.Fatal(err)
		}
		s, err = loadRecordingAudioSettings(path)
		if (err != nil) != c.fail || !c.fail && s.SystemMode != c.mode {
			t.Fatalf("%s: %+v %v", c.json, s, err)
		}
	}
}

func TestRecordingAudioMicModeCompatibilityAndDshowDedup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	for _, c := range []struct {
		json, mode string
		devices    string
		fail       bool
	}{
		{`{}`, "off", "", false}, {`{"mic":""}`, "off", "", false}, {`{"mic":"legacy"}`, "device", "legacy", false},
		{`{"micMode":"off","mic":"legacy","systemMode":"device","system":"legacy"}`, "off", "legacy", false},
		{`{"micMode":"default","mic":"legacy","systemMode":"device","system":"legacy"}`, "default", "legacy", false},
		{`{"micMode":"default","mic":"legacy","systemMode":"loopback"}`, "default", "", false},
		{`{"micMode":"device","mic":"legacy","systemMode":"device","system":"legacy"}`, "device", "legacy", false},
		{`{"micMode":"device"}`, "", "", true}, {`{"micMode":"bad"}`, "", "", true},
	} {
		if err := os.WriteFile(path, []byte(c.json), 0600); err != nil {
			t.Fatal(err)
		}
		s, err := loadRecordingAudioSettings(path)
		if (err != nil) != c.fail || !c.fail && (s.MicMode != c.mode || strings.Join(s.dshowDevices(), ",") != c.devices) {
			t.Fatalf("%s: %+v %v", c.json, s, err)
		}
	}
	s, err := loadRecordingAudioSettings(filepath.Join(t.TempDir(), "absent"))
	if err != nil || s.MicMode != "off" {
		t.Fatal(s, err)
	}
}

func TestRecordingAudioSourceFlagsAndStatistics(t *testing.T) {
	if recordingAudioSystem.dataFlow() != 0 || recordingAudioSystem.streamFlags() != 0x20000 || recordingAudioMicrophone.dataFlow() != 1 || recordingAudioMicrophone.streamFlags() != 0 {
		t.Fatal("source endpoint/flags mismatch")
	}
	f := recordingAudioFormat{Rate: 48000, Channels: 1, ContainerBits: 32, ValidBits: 32, BlockAlign: 4, Float: true}
	var stats recordingAudioStats
	data := make([]byte, 12)
	binary.LittleEndian.PutUint32(data[4:], math.Float32bits(-.5))
	binary.LittleEndian.PutUint32(data[8:], math.Float32bits(.25))
	stats.observe(f, data, 3, 0)
	stats.observe(f, nil, 10, 2)
	if stats.Packets != 2 || stats.Frames != 13 || stats.SilentFrames != 10 || stats.NonzeroSamples != 2 || stats.Peak != .5 {
		t.Fatal(stats)
	}
	var silent recordingAudioStats
	silent.observe(f, make([]byte, 4), 1, 0)
	if silent.Packets != 1 || silent.NonzeroSamples != 0 || silent.SilentFrames != 0 {
		t.Fatal("zero packet and delivered silence conflated", silent)
	}
}

func audioFormatBytes(rate, channels, bits, valid int, float, ext bool, mask uint32) []byte {
	b := make([]byte, 40)
	tag := uint16(1)
	if float {
		tag = 3
	}
	if ext {
		tag = 0xfffe
	}
	binary.LittleEndian.PutUint16(b, tag)
	binary.LittleEndian.PutUint16(b[2:], uint16(channels))
	binary.LittleEndian.PutUint32(b[4:], uint32(rate))
	binary.LittleEndian.PutUint32(b[8:], uint32(rate*channels*bits/8))
	binary.LittleEndian.PutUint16(b[12:], uint16(channels*bits/8))
	binary.LittleEndian.PutUint16(b[14:], uint16(bits))
	if ext {
		binary.LittleEndian.PutUint16(b[16:], 22)
		binary.LittleEndian.PutUint16(b[18:], uint16(valid))
		binary.LittleEndian.PutUint32(b[20:], mask)
		copy(b[24:], []byte{1, 0, 0, 0, 0, 0, 0x10, 0, 0x80, 0, 0, 0xaa, 0, 0x38, 0x9b, 0x71})
		if float {
			b[24] = 3
		}
	}
	return b
}

func TestRecordingAudioFormats(t *testing.T) {
	for _, c := range []struct {
		rate, ch, bits, valid int
		float, ext            bool
		mask                  uint32
		raw                   string
	}{
		{44100, 1, 8, 8, false, false, 0, "u8"}, {48000, 2, 16, 16, false, false, 0, "s16le"},
		{44100, 2, 24, 24, false, true, 3, "s24le"}, {48000, 2, 32, 24, false, true, 3, "s32le"},
		{48000, 2, 32, 32, true, true, 3, "f32le"}, {96000, 6, 32, 32, true, true, 0x3f, "f32le"},
		{48000, 8, 64, 64, true, true, 0x63f, "f64le"},
	} {
		f, err := parseRecordingAudioFormat(audioFormatBytes(c.rate, c.ch, c.bits, c.valid, c.float, c.ext, c.mask))
		if err != nil || f.rawName() != c.raw || f.ValidBits != c.valid {
			t.Fatalf("%+v: %+v %v", c, f, err)
		}
	}
	for _, b := range [][]byte{nil, make([]byte, 18), audioFormatBytes(48000, 6, 32, 32, true, false, 0), audioFormatBytes(48000, 6, 32, 32, true, true, 3), audioFormatBytes(48000, 2, 16, 17, false, true, 3), audioFormatBytes(48000, 2, 24, 24, true, true, 3)} {
		if _, err := parseRecordingAudioFormat(b); err == nil {
			t.Fatalf("invalid format accepted %x", b)
		}
	}
}

type audioShortWriter struct{}

func (audioShortWriter) Write(b []byte) (int, error) { return len(b) - 1, nil }

func TestRecordingAudioSilenceAndTimeline(t *testing.T) {
	for _, rate := range []int{44100, 48000} {
		for _, width := range []int{8, 16, 24, 32} {
			f := recordingAudioFormat{Rate: rate, Channels: 2, ContainerBits: width, ValidBits: width, BlockAlign: 2 * width / 8}
			tl := recordingAudioTimeline{format: f, origin100ns: 100000000}
			var b bytes.Buffer
			// Two 10ms packets separated by 20ms of missing packets, plus
			// 100ms pre-roll silence, then a SILENT packet with nil data.
			frames := uint32(rate / 100)
			payload := bytes.Repeat([]byte{0x21}, int(frames)*f.BlockAlign)
			if err := tl.packet(&b, payload, frames, 500, 101000000, 0); err != nil {
				t.Fatal(err)
			}
			if err := tl.packet(&b, payload, frames, 500+uint64(3*frames), 101300000, 1); err != nil {
				t.Fatal(err)
			}
			if err := tl.packet(&b, nil, frames, 500+uint64(4*frames), 101400000, 2); err != nil {
				t.Fatal(err)
			}
			if tl.frames != int64(rate*15/100) {
				t.Fatalf("frames drift: %d", tl.frames)
			}
			silent := byte(0)
			if width == 8 {
				silent = 0x80
			}
			if !bytes.Equal(b.Bytes()[:rate/10*f.BlockAlign], bytes.Repeat([]byte{silent}, rate/10*f.BlockAlign)) || b.Bytes()[rate/10*f.BlockAlign] != 0x21 || b.Bytes()[len(b.Bytes())-1] != silent {
				t.Fatal("leading/gap/u8 silence corrupt")
			}
			if err := tl.packet(&b, payload, frames, 1, 101500000, 0); err == nil {
				t.Fatal("backwards device accepted")
			}
			if err := f.silence(audioShortWriter{}, 1); err != io.ErrShortWrite {
				t.Fatal(err)
			}
		}
	}
	// Packet timestamp jitter remains on one sample lattice, including 44.1k.
	f := recordingAudioFormat{Rate: 44100, Channels: 1, ContainerBits: 16, ValidBits: 16, BlockAlign: 2}
	tl := recordingAudioTimeline{format: f}
	var b bytes.Buffer
	for i := uint64(0); i < 1000; i++ {
		if err := tl.packet(&b, nil, 441, i*441, i*100000+i%3, 2); err != nil {
			t.Fatal(err)
		}
	}
	if tl.frames != 441000 {
		t.Fatal(tl.frames)
	}
	if err := tl.packet(io.Discard, nil, 1, 441000, 100000000, 4); err == nil {
		t.Fatal("timestamp error accepted")
	}
	if frames, err := audioFrames100ns(math.MaxInt64, 48000); err != nil || frames <= 0 {
		t.Fatal("large timestamp conversion overflowed", frames, err)
	}
	if err := tl.packet(audioShortWriter{}, nil, 441, 441000, 100000000, 2); err != io.ErrShortWrite {
		t.Fatal(err)
	}
}

func TestRecordingAudioAnchorWallDiscontinuity(t *testing.T) {
	base := time.Now()
	a := recordingAudioAnchor{at: base}
	if offset, err := a.videoOffset(base.Add(37*time.Millisecond), base.Add(time.Second)); err != nil || offset != 37*time.Millisecond {
		t.Fatal(offset, err)
	}
	// An explicit wall-only end after a simulated system clock jump must fail.
	if _, err := a.videoOffset(base.Add(37*time.Millisecond), time.Unix(0, base.UnixNano()+int64(time.Second))); err != nil {
		t.Fatal(err)
	}
	if err := validateRecordingAudioWall(int64(2*time.Second), time.Second); err == nil {
		t.Fatal("wall jump accepted")
	}
}

func TestRecordingAudioUnflaggedNoPacketGapAndSlowDrift(t *testing.T) {
	f := recordingAudioFormat{Rate: 48000, Channels: 1, ContainerBits: 16, ValidBits: 16, BlockAlign: 2}
	tl := recordingAudioTimeline{format: f}
	var b bytes.Buffer
	if err := tl.packet(&b, nil, 480, 0, 0, 2); err != nil {
		t.Fatal(err)
	}
	if err := tl.packet(&b, nil, 480, 480, 3000000, 2); err != nil {
		t.Fatal(err)
	}
	if tl.frames != 14880 || len(b.Bytes()) != 14880*2 {
		t.Fatal("unflagged .29s silence was lost", tl.frames)
	}
	tl = recordingAudioTimeline{format: f}
	failed := false
	for i := uint64(0); i < 3000; i++ {
		// One sample of drift per packet is not a no-packet gap. It must
		// eventually fail instead of adding/subtracting samples every packet.
		qpc := i*100000 + i*10000000/48000
		if err := tl.packet(io.Discard, nil, 480, i*480, qpc, 2); err != nil {
			failed = true
			break
		}
	}
	if !failed {
		t.Fatal("cumulative clock drift was silently repaired")
	}
}
