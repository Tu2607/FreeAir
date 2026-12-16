package capture

import (
	"strings"
	"testing"
)

func TestOutputSize(t *testing.T) {
	tests := []struct {
		name                  string
		width, height, target int
		w, h                  int
		scale                 bool
		err                   string
	}{
		{"native 1440p", 2560, 1440, 0, 2560, 1440, false, ""},
		{"native 1080p", 1920, 1080, 0, 1920, 1080, false, ""},
		{"1440p to 1080p", 2560, 1440, 1080, 1920, 1080, true, ""},
		{"1440p to 720p", 2560, 1440, 720, 1280, 720, true, ""},
		{"16:10 to 1080p", 2560, 1600, 1080, 1728, 1080, true, ""},
		{"Retina 14-inch to 1080p", 3024, 1964, 1080, 1662, 1080, true, ""},
		{"explicit 4K downscale", 3840, 2160, 1080, 1920, 1080, true, ""},
		{"already at target", 1920, 1080, 1080, 1920, 1080, false, ""},
		{"16:10 native over limit", 2560, 1600, 0, 0, 0, false, "use --resolution"},
		{"4K native", 3840, 2160, 0, 0, 0, false, "above the 2560x1440 limit"},
		{"32:9 at 1080p too wide", 5120, 1440, 1080, 0, 0, false, "3840 pixels wide"},
		{"32:9 at 720p", 5120, 1440, 720, 2560, 720, true, ""},
		{"wide display at its own height", 3840, 1080, 1080, 0, 0, false, "above the 2560x1440 limit"},
		{"no upscaling", 1280, 720, 1080, 0, 0, false, "does not scale up"},
		{"invalid display", 0, 1440, 0, 0, 0, false, "invalid display size"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, h, scale, err := outputSize(tt.width, tt.height, tt.target)
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) {
					t.Fatalf("error = %v, want containing %q", err, tt.err)
				}
				return
			}
			if err != nil || w != tt.w || h != tt.h || scale != tt.scale {
				t.Fatalf("got %dx%d scale=%v err=%v, want %dx%d scale=%v", w, h, scale, err, tt.w, tt.h, tt.scale)
			}
			if w%2 != 0 || h%2 != 0 || w > MaxWidth || h > MaxHeight {
				t.Fatalf("invalid output %dx%d", w, h)
			}
		})
	}
}

func TestOptionsValidate(t *testing.T) {
	valid := Options{Display: 0, Height: 0, FPS: 60, BitrateMbps: 100}
	if err := valid.validate(); err != nil {
		t.Fatal(err)
	}
	for _, h := range []int{1080, 720} {
		o := valid
		o.Height = h
		if err := o.validate(); err != nil {
			t.Fatalf("height %d: %v", h, err)
		}
	}
	bad := []Options{
		{Display: -1, FPS: 60, BitrateMbps: 100},
		{Height: 1440, FPS: 60, BitrateMbps: 100},
		{Height: 480, FPS: 60, BitrateMbps: 100},
		{FPS: 0, BitrateMbps: 100},
		{FPS: 61, BitrateMbps: 100},
		{FPS: 60, BitrateMbps: 0},
		{FPS: 60, BitrateMbps: 201},
	}
	for _, o := range bad {
		if o.validate() == nil {
			t.Fatalf("%+v accepted", o)
		}
	}
}
