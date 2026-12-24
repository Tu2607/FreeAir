package capture

import (
	"errors"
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

func TestOptionsOutput(t *testing.T) {
	ds := []Display{{Width: 2560, Height: 1440}, {ID: 7, Width: 3840, Height: 2160}}
	if _, _, _, _, err := (Options{Display: 2}).output(ds); err == nil || !strings.Contains(err.Error(), "display 2 not found") {
		t.Fatalf("missing display: %v", err)
	}
	if _, _, _, _, err := (Options{Display: 1}).output(ds); errors.Is(err, ErrNoMainDisplay) || err == nil || !strings.Contains(err.Error(), "use --resolution") {
		t.Fatalf("native 4K: %v", err)
	}
	d, w, h, scale, err := (Options{Display: 1, Height: 1080}).output(ds)
	if err != nil || d.ID != 7 || w != 1920 || h != 1080 || !scale {
		t.Fatalf("explicit downscale: display %d %dx%d scale=%v: %v", d.ID, w, h, scale, err)
	}
}

func TestDisplayZeroIsOnlyTheMainDisplay(t *testing.T) {
	other := Display{ID: 5, Width: 1920, Height: 1080}
	main := Display{ID: 7, Width: 2560, Height: 1440, Main: true}
	for name, ds := range map[string][]Display{"no displays": nil, "none is main": {other}} {
		if d, _, _, _, err := (Options{}).output(ds); !errors.Is(err, ErrNoMainDisplay) {
			t.Errorf("%s: captured display %d, %v", name, d.ID, err)
		}
	}
	if d, _, _, _, err := (Options{}).output([]Display{main, other}); err != nil || d.ID != main.ID {
		t.Errorf("captured display %d, %v", d.ID, err)
	}
	// The rule does not affect a display chosen by ID.
	if d, _, _, _, err := (Options{DisplayID: 5}).output([]Display{other}); err != nil || d.ID != other.ID {
		t.Errorf("captured display %d, %v", d.ID, err)
	}
}

func TestStopError(t *testing.T) {
	const message = "capture stopped: Failed to find any displays or windows to capture"
	for _, lost := range []bool{false, true} {
		h := newHarness()
		h.fail(stopError(message, lost))
		_, err := h.Next(t.Context())
		if errors.Is(err, ErrDisplayLost) != lost || !strings.Contains(err.Error(), message) {
			t.Errorf("display lost %v: %v", lost, err)
		}
		h.Close()
	}
}

func TestOptionsValidate(t *testing.T) {
	valid := Options{Display: 0, Height: 0, FPS: 60, BitrateMbps: 100}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, h := range []int{1080, 720} {
		o := valid
		o.Height = h
		if err := o.Validate(); err != nil {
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
		if o.Validate() == nil {
			t.Fatalf("%+v accepted", o)
		}
	}
}

func TestDisplayIDSurvivesReordering(t *testing.T) {
	main := Display{ID: 1, Width: 2560, Height: 1440, Main: true}
	chosen := Display{ID: 5, Width: 1920, Height: 1080}
	private := Display{ID: 9, Width: 1920, Height: 1080}
	o := Options{Display: 1, DisplayID: chosen.ID}
	for name, ds := range map[string][]Display{
		"unchanged": {main, chosen, private},
		"reordered": {main, private, chosen},
		"now main":  {chosen, main},
	} {
		if d, _, _, _, err := o.output(ds); err != nil || d.ID != chosen.ID {
			t.Errorf("%s: captured display %d, %v", name, d.ID, err)
		}
	}
	// Index 1 exists, but it is a different screen.
	if d, _, _, _, err := o.output([]Display{main, private}); err == nil || !strings.Contains(err.Error(), "no longer available") {
		t.Errorf("removed: captured display %d, %v", d.ID, err)
	}
}
