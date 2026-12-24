package standin

/*
#cgo LDFLAGS: -framework CoreFoundation -framework CoreGraphics -framework ColorSync
#include "native.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"unicode"
	"unsafe"
)

func readSettings() (settings, error) {
	data, err := os.ReadFile(domain + ".plist")
	if err != nil {
		return settings{}, err
	}
	return parseSettings(data)
}

func parseSettings(data []byte) (settings, error) {
	var result C.Saved
	if len(data) == 0 || C.parseSaved(unsafe.Pointer(&data[0]), C.size_t(len(data)), &result) == 0 {
		return settings{}, errors.New("invalid WindowServer preferences dictionary")
	}
	// Native strings have a leading quote marker. Escape their contents for the terminal.
	value := func(p *C.char) string {
		s := C.GoString(p)
		if str, ok := strings.CutPrefix(s, `"`); ok {
			return strconv.Quote(str)
		}
		return s
	}
	return settings{value(&result.width[0]), value(&result.height[0])}, nil
}

func currentDisplay() (name, resolution, active string) {
	d := C.mainDisplay()
	name, resolution, active = "unknown", "unknown", "unknown"
	if s := C.GoString(&d.name[0]); s != "" && strings.IndexFunc(s, unicode.IsControl) < 0 {
		name = s
	}
	if d.vendor == 0x756e6b6e && d.model == 0x76697274 {
		name, active = "macOS stand-in", "Yes"
	} else if d.vendor != 0 && d.model != 0 {
		active = "No"
	}
	if d.width > 0 && d.height > 0 {
		resolution = fmt.Sprintf("%d × %d", d.width, d.height)
		if d.hz > 0 {
			resolution += fmt.Sprintf(" @ %.5g Hz", d.hz)
		} else {
			resolution += " @ unknown Hz"
		}
	}
	return
}
