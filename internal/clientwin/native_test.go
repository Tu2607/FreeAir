package clientwin

import (
	"errors"
	"strings"
	"testing"
	"unsafe"

	"freeair/internal/transport"
)

// Offsets follow the C declarations in native/win_renderer/renderer_api.h.
func TestRendererABI(t *testing.T) {
	var c rendererConfig
	var s Stats
	for _, f := range []struct {
		name      string
		got, want uintptr
	}{
		{"RendererConfig size", unsafe.Sizeof(c), 24},
		{"width", unsafe.Offsetof(c.width), 0},
		{"height", unsafe.Offsetof(c.height), 4},
		{"codec_id", unsafe.Offsetof(c.codecID), 8},
		{"bit_depth", unsafe.Offsetof(c.bitDepth), 12},
		{"vsync", unsafe.Offsetof(c.vsync), 16},
		{"integer_scale", unsafe.Offsetof(c.integerScale), 20},
		{"RendererStats size", unsafe.Sizeof(s), 72},
		{"frames_decoded", unsafe.Offsetof(s.FramesDecoded), 0},
		{"frames_presented", unsafe.Offsetof(s.FramesPresented), 8},
		{"frames_dropped", unsafe.Offsetof(s.FramesDropped), 16},
		{"decode_time_us", unsafe.Offsetof(s.DecodeTimeUS), 24},
		{"present_time_us", unsafe.Offsetof(s.PresentTimeUS), 32},
		{"avg_decode_ms", unsafe.Offsetof(s.AvgDecodeMS), 40},
		{"avg_present_ms", unsafe.Offsetof(s.AvgPresentMS), 48},
		{"stream_width", unsafe.Offsetof(s.StreamWidth), 56},
		{"stream_height", unsafe.Offsetof(s.StreamHeight), 60},
		{"hw_accelerated", unsafe.Offsetof(s.HWAccelerated), 64},
		{"reserved", unsafe.Offsetof(s.Reserved), 68},
	} {
		if f.got != f.want {
			t.Errorf("%s = %d, want %d", f.name, f.got, f.want)
		}
	}
}

func TestResultError(t *testing.T) {
	for _, tt := range []struct {
		code        int32
		fail, fatal bool
	}{
		{0, false, false},
		{resultSkipped, false, false},
		{resultRecoverable, true, false},
		{-2, true, true},
		{-99, true, true}, // unknown codes fail closed
	} {
		err := resultError("decode", tt.code, "device removed")
		var fatal *transport.FatalError
		if (err != nil) != tt.fail || errors.As(err, &fatal) != tt.fatal {
			t.Errorf("code %d: got %v", tt.code, err)
		}
		if err != nil && !strings.Contains(err.Error(), "device removed") {
			t.Errorf("code %d lost the diagnostic: %v", tt.code, err)
		}
	}
}

func TestFitWindow(t *testing.T) {
	work := rect{0, 0, 1920, 1040}
	left := rect{-2560, -200, 0, 1200} // a monitor left of and above the primary
	for _, tt := range []struct {
		name               string
		work, window, want rect
	}{
		{"fits", work, rect{100, 100, 900, 700}, rect{100, 100, 900, 700}},
		{"too large", work, rect{100, 100, 2676, 1579}, work},
		{"too wide", work, rect{100, 100, 2100, 700}, rect{0, 100, 1920, 700}},
		{"past bottom right", work, rect{1500, 900, 2300, 1500}, rect{1120, 440, 1920, 1040}},
		{"past top left", work, rect{-8, -8, 792, 592}, rect{0, 0, 800, 600}},
		{"negative monitor", left, rect{-100, 0, 700, 600}, rect{-800, 0, 0, 600}},
	} {
		if got := fitWindow(tt.work, tt.window); got != tt.want {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}
