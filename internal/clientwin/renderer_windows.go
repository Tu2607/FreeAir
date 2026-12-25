package clientwin

import (
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// rendererAPI holds the exports of win_renderer.dll.
type rendererAPI struct {
	create, configureStream, decode, present, decodeAndPresent *windows.Proc
	resize, getStats, lastError, destroy                       *windows.Proc
}

// loadRenderer loads the DLL beside the executable. Its dependencies may come
// only from that directory or System32. The DLL stays loaded until exit, so later
// sessions get the same copy.
func loadRenderer() (*rendererAPI, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(filepath.Dir(exe), "win_renderer.dll")
	handle, err := windows.LoadLibraryEx(path, 0,
		windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return nil, fmt.Errorf("load %s and its FFmpeg DLLs: %w", path, err)
	}
	dll := &windows.DLL{Name: path, Handle: handle}
	api := new(rendererAPI)
	for _, export := range []struct {
		name string
		proc **windows.Proc
	}{
		{"RendererCreate", &api.create},
		{"RendererConfigureStream", &api.configureStream},
		{"RendererDecode", &api.decode},
		{"RendererPresent", &api.present},
		{"RendererDecodeAndPresent", &api.decodeAndPresent},
		{"RendererResize", &api.resize},
		{"RendererGetStats", &api.getStats},
		{"RendererLastError", &api.lastError},
		{"RendererDestroy", &api.destroy},
	} {
		if *export.proc, err = dll.FindProc(export.name); err != nil {
			return nil, err
		}
	}
	return api, nil
}

// nativeRenderer implements Renderer. Pointers are converted inside each Call
// so the Go runtime keeps their memory alive until the native call returns.
type nativeRenderer struct {
	api    *rendererAPI
	window *Window
	handle uintptr
}

// OpenRenderer loads the native renderer and attaches it to the window. Call it
// on the locked render thread while Run is pumping messages on the UI thread.
func (w *Window) OpenRenderer(integerScale bool) (Renderer, error) {
	api, err := loadRenderer()
	if err != nil {
		return nil, err
	}
	cfg := rendererConfig{codecID: codecHEVC, bitDepth: 10}
	if integerScale {
		cfg.integerScale = 1
	}
	var text [rendererErrorLength]byte
	handle, _, _ := api.create.Call(w.hwnd, uintptr(unsafe.Pointer(&cfg)),
		uintptr(unsafe.Pointer(&text[0])), rendererErrorLength)
	if handle == 0 {
		return nil, fmt.Errorf("create renderer: %s", windows.ByteSliceToString(text[:]))
	}
	r := &nativeRenderer{api: api, window: w, handle: handle}
	if err := w.call(func() { w.renderer = r }); err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}

func (r *nativeRenderer) ConfigureStream(width, height uint32) error {
	code, _, _ := r.api.configureStream.Call(r.handle, uintptr(width), uintptr(height))
	return r.check("configuration", code)
}

func (r *nativeRenderer) Decode(picture []byte, frameID uint64, flags DecodeFlags) error {
	code, _, _ := r.api.decode.Call(r.handle, uintptr(unsafe.Pointer(unsafe.SliceData(picture))),
		uintptr(len(picture)), uintptr(frameID), uintptr(flags))
	return r.check("decode", code)
}

func (r *nativeRenderer) Present(frameID uint64) (bool, error) {
	code, _, _ := r.api.present.Call(r.handle, uintptr(frameID))
	if err := r.check("presentation", code); err != nil {
		return false, err
	}
	return int32(code) != resultSkipped, nil
}

func (r *nativeRenderer) Stats() Stats {
	var s Stats
	r.api.getStats.Call(r.handle, uintptr(unsafe.Pointer(&s)))
	return s
}

// resize runs on the UI thread. The DLL only records the size for the render
// thread, so it does not block.
func (r *nativeRenderer) resize(width, height uint32) {
	r.api.resize.Call(r.handle, uintptr(width), uintptr(height))
}

// Close detaches the renderer on the UI thread first, so WM_SIZE can never use
// a destroyed handle. call fails only once the window is gone, and with it
// every callback.
func (r *nativeRenderer) Close() {
	if r.handle == 0 {
		return
	}
	_ = r.window.call(func() { r.window.renderer = nil })
	r.api.destroy.Call(r.handle)
	r.handle = 0
}

// check reads a C int result, which occupies only the low half of the register.
func (r *nativeRenderer) check(operation string, result uintptr) error {
	code := int32(result)
	if code >= 0 {
		return nil
	}
	var text [rendererErrorLength]byte
	r.api.lastError.Call(r.handle, uintptr(unsafe.Pointer(&text[0])), rendererErrorLength)
	return resultError(operation, code, windows.ByteSliceToString(text[:]))
}
