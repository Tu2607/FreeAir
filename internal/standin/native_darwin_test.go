//go:build cgo

package standin

import "testing"

func TestParseSettings(t *testing.T) {
	for _, bad := range []string{"", "garbage", "<array/>", "<dict>"} {
		if _, err := parseSettings([]byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, tc := range []struct {
		entry string
		want  settings
	}{
		{"", defaults},
		{"<key>DefaultVFBWide</key><integer>2560</integer><key>DefaultVFBHigh</key><integer>1440</integer>", qhd},
		{"<key>DefaultVFBWide</key><string>2560</string>", settings{`"2560"`, "absent"}},
		{"<key>DefaultVFBWide</key><true/><key>DefaultVFBHigh</key><real>1440</real>", settings{"true", "real (1440)"}},
	} {
		got, err := parseSettings([]byte("<plist version=\"1.0\"><dict>" + tc.entry + "</dict></plist>"))
		if err != nil || got != tc.want {
			t.Errorf("%q: got %v, %v", tc.entry, got, err)
		}
	}
}
