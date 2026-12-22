#pragma once
#include <stdint.h>

#ifdef _WIN32
#ifdef FA_RENDERER_EXPORTS
#define FA_API __declspec(dllexport)
#else
#define FA_API __declspec(dllimport)
#endif
#else
#define FA_API
#endif

#ifdef __cplusplus
extern "C" {
#endif

typedef struct RendererHandle RendererHandle;

enum {
    RENDERER_CODEC_HEVC = 1,
};

enum {
    RENDERER_DECODE_NONE = 0,
    RENDERER_DECODE_KEYFRAME = 1u << 0,
    RENDERER_DECODE_REFERENCE_ONLY = 1u << 1,
    RENDERER_DECODE_FLUSH = 1u << 2,
};

// Negative results of every function that returns int.
enum {
    // A damaged picture or missing reference. Decoding a fresh IDR can recover.
    RENDERER_ERROR_RECOVERABLE = -1,
    // A lost device, unsupported format, failed configuration or presentation, or invalid API use.
    RENDERER_ERROR_FATAL = -2,
};

typedef struct RendererConfig {
    uint32_t width;
    uint32_t height;
    uint32_t codec_id;
    uint32_t bit_depth;
    uint32_t vsync;
    uint32_t integer_scale;
} RendererConfig;

typedef struct RendererStats {
    uint64_t frames_decoded;
    uint64_t frames_presented;
    uint64_t frames_dropped;
    uint64_t decode_time_us;
    uint64_t present_time_us;
    double avg_decode_ms;
    double avg_present_ms;
    uint32_t stream_width;
    uint32_t stream_height;
    uint32_t hw_accelerated;
    uint32_t reserved;
} RendererStats;

// Serialize decode, configuration, presentation and destruction on one render thread.
// Resize and stats may run concurrently. Stop all callers before destruction.
// Input belongs to the caller and may be reused immediately after Decode.
// Presentation returns 0 on success, 1 when skipped (retryable), negative on error.
// Only decoding returns RENDERER_ERROR_RECOVERABLE. All other failures are fatal.
// Frame ID zero redraws the last successful presentation.
FA_API RendererHandle *RendererCreate(void *hwnd, const RendererConfig *cfg, char *err_buf, int err_buf_len);
FA_API int RendererConfigureStream(RendererHandle *h, uint32_t width, uint32_t height);
FA_API int RendererDecode(RendererHandle *h, const uint8_t *annex_b, uint32_t len, uint64_t frame_id,
                          uint32_t flags);
FA_API int RendererPresent(RendererHandle *h, uint64_t frame_id);
FA_API int RendererDecodeAndPresent(RendererHandle *h, const uint8_t *annex_b, uint32_t len,
                                    uint64_t frame_id, uint32_t flags);
FA_API int RendererResize(RendererHandle *h, uint32_t width, uint32_t height);
FA_API void RendererGetStats(const RendererHandle *h, RendererStats *out);
FA_API int RendererLastError(const RendererHandle *h, char *err_buf, int err_buf_len);
FA_API void RendererDestroy(RendererHandle *h);

#ifdef __cplusplus
}
#endif
