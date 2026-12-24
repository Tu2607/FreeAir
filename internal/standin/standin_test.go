package standin

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestReadOnly(t *testing.T) {
	for _, tc := range []struct {
		action       string
		saved        settings
		answer, want string
		ok           bool
	}{
		{"1440p", qhd, "", "already", true},
		{"reset", defaults, "", "already", true},
		{"status", qhd, "", "Saved resolution:    2560 × 1440", true},
		{"status", defaults, "", "macOS default", true},
		{"status", settings{"absent", "1440"}, "", "DefaultVFBWide=absent, DefaultVFBHigh=1440", true},
		{"1440p", settings{"2560", "absent"}, "yes\n", "DefaultVFBHigh=absent", false},
		{"reset", settings{"absent", "1440"}, "yes\n", "DefaultVFBWide=absent", false},
		{"reset", settings{"1920", "1080"}, "yes\n", "DefaultVFBWide=1920", false},
		{"1440p", defaults, "no\n", "cancelled", false},
		{"reset", qhd, "\n", "cancelled", false},
		{"reset", qhd, "", "confirmation required", false},
		{"1080p", qhd, "yes\n", "expected", false},
	} {
		sys := system{read: func() (settings, error) { return tc.saved, nil }}
		if tc.action == "status" {
			sys.display = func() (string, string, string) { return "Dell", "1920 × 1080 @ 60 Hz", "No" }
		}
		var out strings.Builder
		err := sys.run(tc.action, strings.NewReader(tc.answer), &out)
		if (err == nil) != tc.ok {
			t.Fatalf("%s %s: %v", tc.action, tc.saved, err)
		}
		if err != nil {
			out.WriteString(err.Error())
		}
		if !strings.Contains(out.String(), tc.want) {
			t.Errorf("missing %q in %q", tc.want, out.String())
		}
		if tc.action == "status" && !strings.Contains(out.String(), "Current display:     Dell\nCurrent resolution:  1920 × 1080 @ 60 Hz\nScope:               System-wide\nStand-in active:     No") {
			t.Errorf("bad status %q", out.String())
		}
	}
}

func TestRootAndReadError(t *testing.T) {
	for _, action := range []string{"status", "1440p", "reset"} {
		if err := (system{root: true}).run(action, nil, nil); err == nil || !strings.Contains(err.Error(), "without sudo") {
			t.Fatal(err)
		}
		fail := errors.New("unreadable")
		sys := system{read: func() (settings, error) { return settings{}, fail }, display: func() (string, string, string) { return "unknown", "unknown", "unknown" }}
		var out strings.Builder
		if err := sys.run(action, nil, &out); !errors.Is(err, fail) {
			t.Fatal(err)
		}
		if action == "status" && !strings.Contains(out.String(), "Saved resolution:    unknown") {
			t.Fatal(out.String())
		}
	}
}

func TestChanges(t *testing.T) {
	const prefix = "/usr/bin/sudo /usr/bin/defaults "
	const write = prefix + "write /Library/Preferences/com.apple.windowserver.displays "
	const remove = prefix + "delete /Library/Preferences/com.apple.windowserver.displays "
	const setWidth = write + "DefaultVFBWide -int 2560"
	const delWidth = remove + "DefaultVFBWide"
	other := settings{"1024", "768"}
	for _, change := range []struct {
		action              string
		from, to            settings
		first, second, undo string
	}{
		{"1440p", defaults, qhd, setWidth, write + "DefaultVFBHigh -int 1440", delWidth},
		{"reset", qhd, defaults, delWidth, remove + "DefaultVFBHigh", setWidth},
	} {
		partial := settings{change.to.width, change.from.height}
		a, b, c := change.first, change.second, change.undo
		for _, tc := range []struct {
			name     string
			reads    []settings
			commands []string
			failAt   int
			want     string
		}{
			{"success", []settings{change.from, change.from, partial, change.to}, []string{a, b}, 0, "Restart"},
			{"refused", []settings{change.from, change.from}, []string{a}, 1, "denied"},
			{"rollback", []settings{change.from, change.from, partial, partial, change.from}, []string{a, b, c}, 2, "restored"},
			{"rollback failed", []settings{change.from, change.from, partial, partial, partial}, []string{a, b, c}, 3, c},
			{"rollback mismatch", []settings{change.from, change.from, partial, partial, other}, []string{a, b, c}, 2, other.String()},
			{"during confirmation", []settings{change.from, other}, nil, 0, other.String()},
			{"unreadable after width", []settings{change.from, change.from, {}}, []string{a}, 0, c},
			{"unreadable before rollback", []settings{change.from, change.from, partial, {}}, []string{a, b}, 2, c},
			{"unreadable after rollback", []settings{change.from, change.from, partial, partial, {}}, []string{a, b, c}, 2, c},
			{"after first", []settings{change.from, change.from, other}, []string{a}, 0, other.String()},
			{"before rollback", []settings{change.from, change.from, partial, other}, []string{a, b}, 2, other.String()},
			{"readback mismatch", []settings{change.from, change.from, partial, other}, []string{a, b}, 0, other.String()},
		} {
			t.Run(change.action+"/"+tc.name, func(t *testing.T) {
				var calls int
				reads := tc.reads
				sys := system{
					read: func() (settings, error) {
						s := reads[0]
						reads = reads[1:]
						if s == (settings{}) {
							return s, errors.New("unreadable")
						}
						return s, nil
					},
					execute: func(path string, args ...string) error {
						argv := append([]string{path}, args...)
						if calls >= len(tc.commands) || !slices.Equal(argv, strings.Fields(tc.commands[calls])) {
							t.Fatalf("unexpected command %d: %q", calls, argv)
						}
						calls++
						if calls == tc.failAt || (tc.failAt == 3 && calls == 2) {
							return errors.New("denied")
						}
						return nil
					},
				}
				var out strings.Builder
				err := sys.run(change.action, strings.NewReader("yes\n"), &out)
				if len(reads) != 0 || calls != len(tc.commands) {
					t.Fatalf("remaining reads %v, command count %d", reads, calls)
				}
				if (err == nil) != (tc.name == "success") {
					t.Fatalf("unexpected result %v", err)
				}
				if err != nil {
					out.WriteString(err.Error())
				}
				if tc.want == c && (!strings.Contains(out.String(), "Only if it shows "+partial.String()) || !strings.Contains(out.String(), "--stand-in-resolution status")) {
					t.Error(out.String())
				}
				for _, want := range []string{"undocumented", "every user", "macOS update", tc.want} {
					if !strings.Contains(out.String(), want) {
						t.Errorf("missing %q in %q", want, out.String())
					}
				}
			})
		}
	}
}
