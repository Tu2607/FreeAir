// Package clientwin plays an authenticated FreeAir session in a native window.
package clientwin

// DecodeFlags match the RENDERER_DECODE values in renderer_api.h.
type DecodeFlags uint32

const (
	DecodeKeyframe      DecodeFlags = 1 << 0
	DecodeReferenceOnly DecodeFlags = 1 << 1
	DecodeFlush         DecodeFlags = 1 << 2
)

// Renderer decodes and presents on the GPU. One render thread makes every
// call, including Close. Input may be reused as soon as Decode returns.
// Errors that cannot be recovered with a fresh IDR are *transport.FatalError.
type Renderer interface {
	ConfigureStream(width, height uint32) error
	Decode(picture []byte, frameID uint64, flags DecodeFlags) error
	// Present shows a decoded picture, or redraws the last one for ID zero.
	// shown is false with a nil error while the window is hidden or occluded;
	// the picture then stays available for a retry.
	Present(frameID uint64) (shown bool, err error)
	Stats() Stats
	Close()
}

// Stats has the exact layout of RendererStats in renderer_api.h.
type Stats struct {
	FramesDecoded   uint64
	FramesPresented uint64
	FramesDropped   uint64
	DecodeTimeUS    uint64
	PresentTimeUS   uint64
	AvgDecodeMS     float64
	AvgPresentMS    float64
	StreamWidth     uint32
	StreamHeight    uint32
	HWAccelerated   uint32
	Reserved        uint32
}
