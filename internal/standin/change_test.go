package standin

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestCommands(t *testing.T) {
	const domain = "/Library/Preferences/com.apple.windowserver.displays"
	for got, want := range map[string]string{
		setQHD: "/usr/bin/defaults write " + domain + " DefaultVFBWide -int 2560 && " +
			"/usr/bin/defaults write " + domain + " DefaultVFBHigh -int 1440",
		setDefault: "/usr/bin/defaults delete " + domain + " DefaultVFBWide; " +
			"/usr/bin/defaults delete " + domain + " DefaultVFBHigh",
	} {
		if got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}

func TestState(t *testing.T) {
	for s, want := range map[settings]Kind{
		defaults:                 Default,
		qhd:                      QHD,
		{"2560", "absent"}:       Half,
		{"absent", "1440"}:       Half,
		{"1920", "1080"}:         Unknown,
		{"2560", "1080"}:         Unknown,
		{"absent", "1080"}:       Unknown,
		{`"2560"`, "1440"}:       Unknown,
		{"real (2560)", "1440"}:  Unknown,
		{"unsupported type", ""}: Unknown,
	} {
		got := s.state()
		if got.Kind != want || got.Values != "DefaultVFBWide="+s.width+", DefaultVFBHigh="+s.height {
			t.Errorf("%v: got %+v, want kind %d", s, got, want)
		}
	}
}

func TestChange(t *testing.T) {
	half, otherHalf, other := settings{"2560", "absent"}, settings{"absent", "1440"}, settings{"1920", "1080"}
	unreadable, denied := errors.New("unreadable"), errors.New("denied")
	none := settings{} // cannot be read
	for name, tc := range map[string]struct {
		target        Kind
		before, after settings
		admin         error
		command       string // empty if macOS must not be asked
		want          error  // nil for success
		text          string // part of the error, if want is not enough
	}{
		"set":                       {QHD, defaults, qhd, nil, setQHD, nil, ""},
		"reset":                     {Default, qhd, defaults, nil, setDefault, nil, ""},
		"already set":               {QHD, qhd, qhd, nil, "", nil, ""},
		"already reset":             {Default, defaults, defaults, nil, "", nil, ""},
		"finish a half change":      {QHD, half, qhd, nil, setQHD, nil, ""},
		"undo a half change":        {Default, half, defaults, nil, setDefault, nil, ""},
		"undo the other half":       {QHD, otherHalf, qhd, nil, setQHD, nil, ""},
		"one key already absent":    {Default, otherHalf, defaults, denied, setDefault, nil, ""}, // the command fails but works
		"cancelled":                 {QHD, defaults, defaults, ErrCancelled, setQHD, ErrCancelled, ""},
		"undo cancelled":            {Default, half, half, ErrCancelled, setDefault, ErrCancelled, ""},
		"refused":                   {QHD, defaults, defaults, denied, setQHD, denied, ""},
		"nothing saved":             {QHD, defaults, defaults, nil, setQHD, nil, "did not save"},
		"half changed":              {QHD, defaults, half, denied, setQHD, ErrHalf, "denied"},
		"half reset":                {Default, qhd, otherHalf, nil, setDefault, ErrHalf, ""},
		"changed by something else": {QHD, defaults, other, nil, setQHD, nil, "DefaultVFBWide=1920, DefaultVFBHigh=1080"},
		"unknown before":            {QHD, other, other, nil, "", ErrUnknown, ""},
		"unknown before a reset":    {Default, other, other, nil, "", ErrUnknown, ""},
		"unreadable before":         {QHD, none, none, nil, "", unreadable, ""},
		"unreadable after":          {QHD, defaults, none, denied, setQHD, unreadable, "denied"},
		"no target":                 {Half, defaults, defaults, nil, "", nil, "only be 1440p"},
	} {
		t.Run(name, func(t *testing.T) {
			now := tc.before
			var commands []string
			got, err := change(tc.target, func() (settings, error) {
				if now == none {
					return now, unreadable
				}
				return now, nil
			}, func(command string) error {
				commands = append(commands, command)
				now = tc.after
				return tc.admin
			})
			var want []string
			if tc.command != "" {
				want = []string{tc.command}
			}
			if !slices.Equal(commands, want) {
				t.Errorf("ran %q, want %q", commands, want)
			}
			if tc.want == nil && tc.text == "" {
				if err != nil || got.Kind != tc.target {
					t.Errorf("got %+v, %v", got, err)
				}
				return
			}
			if err == nil || tc.want != nil && !errors.Is(err, tc.want) || !strings.Contains(err.Error(), tc.text) {
				t.Errorf("got %v, want %v %q", err, tc.want, tc.text)
			}
			if now != none && tc.target != Half && got != now.state() {
				t.Errorf("got state %+v, want %+v", got, now.state())
			}
		})
	}
}

// TestOnlyChangeAsksForAdministratorRights reads the source, so that a second
// way to these rights cannot be added by accident.
func TestOnlyChangeAsksForAdministratorRights(t *testing.T) {
	root := filepath.Join("..", "..")
	rights := regexp.MustCompile(`(?i)administrator privileges|osascript|NSAppleScript|AuthorizationCreate|AuthorizationExecute|` +
		`AuthorizationCopyRights|SMJobBless|SMAppService|authtrampoline|/usr/bin/sudo|requireAdministrator|highestAvailable|"runas"`)
	caller := regexp.MustCompile(`\brunAsAdmin\b`)
	change := regexp.MustCompile(`\bstandin\.Change\b`)
	var asks, calls, changes []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		name = filepath.ToSlash(name)
		if d.IsDir() {
			if name == ".git" || name == "build" || name == "dist" || name == "docs" {
				return filepath.SkipDir
			}
			return nil
		}
		if !slices.Contains([]string{".go", ".m", ".c", ".cpp", ".h", ".hpp", ".sh", ".ps1", ".plist", ".manifest", ".txt"}, filepath.Ext(name)) ||
			strings.HasPrefix(name, "internal/standin/") && strings.HasSuffix(name, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if rights.Match(data) {
			asks = append(asks, name)
		}
		if caller.Match(data) {
			calls = append(calls, name)
		}
		if change.Match(data) {
			changes = append(changes, name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range asks {
		// standin.go holds the command-line path, where sudo asks in the terminal.
		if name != "internal/standin/admin_darwin.go" && name != "internal/standin/standin.go" {
			t.Errorf("%s can ask for administrator rights", name)
		}
	}
	if want := []string{"internal/standin/admin_darwin.go", "internal/standin/change.go", "internal/standin/stub.go"}; !slices.Equal(calls, want) {
		t.Errorf("runAsAdmin is used in %q, want %q", calls, want)
	}
	if want := []string{"cmd/hostapp/system.go"}; !slices.Equal(changes, want) {
		t.Errorf("standin.Change is used in %q, want %q", changes, want)
	}
}
