#include "renderer_api.h"
#include "d3d11_presenter.hpp"
#include "hw_decoder.hpp"

#include <algorithm>
#include <array>
#include <atomic>
#include <chrono>
#include <cstring>
#include <mutex>
#include <new>
#include <string>

extern "C" {
#include <libavutil/hwcontext_d3d11va.h>
}

static_assert(sizeof(RendererConfig) == 24, "RendererConfig ABI size changed");
static_assert(sizeof(RendererStats) == 72, "RendererStats ABI size changed");

struct RendererHandle {
    D3D11Presenter presenter;
    HardwareDecoder decoder;
    std::array<AVFrame *, 3> queued{};
    std::array<uint64_t, 3> ids{};
    size_t count = 0;
    AVFrame *decode_frame = nullptr;
    AVFrame *last_presented = nullptr;
    uint64_t last_decoded_id = 0;
    std::string error;
    mutable std::mutex mutex;
    std::atomic<uint64_t> decoded{0}, presented{0}, dropped{0}, decode_us{0}, present_us{0};
    std::atomic<uint32_t> stream_width{0}, stream_height{0};
    std::atomic<uint32_t> hw_active{0};
    bool vsync = false;

    ~RendererHandle() {
        for (auto *&frame : queued)
            av_frame_free(&frame);
        av_frame_free(&decode_frame);
        av_frame_free(&last_presented);
    }
};

namespace {
void StoreError(RendererHandle *h, const std::string &value) {
    if (h)
        h->error = value;
}
int CopyError(const std::string &value, char *out, int len) {
    if (!out || len <= 0)
        return RENDERER_ERROR_FATAL;
    const size_t n = std::min(value.size(), static_cast<size_t>(len - 1));
    std::memcpy(out, value.data(), n);
    out[n] = '\0';
    return static_cast<int>(n);
}
void ClearQueued(RendererHandle *h, bool count_drops) {
    for (size_t i = 0; i < h->count; ++i) {
        av_frame_unref(h->queued[i]);
        if (count_drops)
            h->dropped.fetch_add(1, std::memory_order_relaxed);
    }
    h->count = 0;
}
void RemovePrefix(RendererHandle *h, size_t count, bool count_drops) {
    if (count > h->count)
        count = h->count;
    if (count == 0)
        return;
    for (size_t i = 0; i < count; ++i) {
        av_frame_unref(h->queued[i]);
        if (count_drops)
            h->dropped.fetch_add(1, std::memory_order_relaxed);
    }
    for (size_t i = count; i < h->count; ++i) {
        av_frame_unref(h->queued[i - count]);
        av_frame_move_ref(h->queued[i - count], h->queued[i]);
        h->ids[i - count] = h->ids[i];
    }
    h->count -= count;
}
int PresentFrame(RendererHandle *h, AVFrame *frame, bool queue_frame, size_t queue_index) {
    if (!frame) {
        StoreError(h, "Unknown frame_id");
        return RENDERER_ERROR_FATAL;
    }
    auto *texture = reinterpret_cast<ID3D11Texture2D *>(frame->data[0]);
    const uint32_t slice =
        frame->data[1] ? static_cast<uint32_t>(reinterpret_cast<uintptr_t>(frame->data[1])) : 0;
    std::string error;
    const auto start = std::chrono::steady_clock::now();
    const int result = h->presenter.Present(texture, slice, static_cast<uint32_t>(frame->width),
                                            static_cast<uint32_t>(frame->height), error);
    const auto elapsed =
        std::chrono::duration_cast<std::chrono::microseconds>(std::chrono::steady_clock::now() - start)
            .count();
    if (result < 0) {
        StoreError(h, error);
        return RENDERER_ERROR_FATAL;
    }
    if (result > 0)
        return 1; // Keep queued reference and ID for retry.
    if (queue_frame) {
        h->present_us.fetch_add(static_cast<uint64_t>(elapsed), std::memory_order_relaxed);
        av_frame_unref(h->last_presented);
        av_frame_move_ref(h->last_presented, frame);
        RemovePrefix(h, queue_index + 1, false);
        h->presented.fetch_add(1, std::memory_order_relaxed);
    }
    return 0;
}
} // namespace

extern "C" FA_API RendererHandle *RendererCreate(void *hwnd, const RendererConfig *cfg, char *err_buf,
                                                 int err_buf_len) {
    if (!hwnd || !cfg || cfg->codec_id != RENDERER_CODEC_HEVC || cfg->bit_depth != 10 || cfg->width > 2560 ||
        cfg->height > 1440 || ((cfg->width == 0) != (cfg->height == 0)) || cfg->vsync > 1 ||
        cfg->integer_scale > 1) {
        CopyError("Invalid renderer configuration (requires HEVC Main10 <=2560x1440)", err_buf, err_buf_len);
        return nullptr;
    }
    auto *h = new (std::nothrow) RendererHandle();
    if (!h) {
        CopyError("Out of memory", err_buf, err_buf_len);
        return nullptr;
    }
    h->vsync = cfg->vsync != 0;
    std::string error;
    if (!h->presenter.Initialize(static_cast<HWND>(hwnd), h->vsync, cfg->integer_scale != 0, error) ||
        !h->decoder.Initialize(h->presenter.device(), cfg->width, cfg->height, error)) {
        CopyError(error, err_buf, err_buf_len);
        delete h;
        return nullptr;
    }
    for (auto &frame : h->queued)
        frame = av_frame_alloc();
    h->last_presented = av_frame_alloc();
    h->decode_frame = av_frame_alloc();
    if (!h->last_presented || !h->decode_frame ||
        std::find(h->queued.begin(), h->queued.end(), nullptr) != h->queued.end()) {
        CopyError("Unable to allocate renderer frames", err_buf, err_buf_len);
        delete h;
        return nullptr;
    }
    if (err_buf && err_buf_len > 0)
        err_buf[0] = '\0';
    return h;
}

extern "C" FA_API int RendererConfigureStream(RendererHandle *h, uint32_t width, uint32_t height) {
    if (!h)
        return RENDERER_ERROR_FATAL;
    std::lock_guard<std::mutex> lock(h->mutex);
    if (width == 0 || height == 0 || width > 2560 || height > 1440) {
        StoreError(h, "Configured dimensions must be within 1..2560x1440");
        return RENDERER_ERROR_FATAL;
    }
    if (!h->decoder.Configure(width, height, h->error))
        return RENDERER_ERROR_FATAL;
    ClearQueued(h, true);
    h->last_decoded_id = 0;
    return 0;
}

extern "C" FA_API int RendererDecode(RendererHandle *h, const uint8_t *data, uint32_t len, uint64_t frame_id,
                                     uint32_t flags) {
    if (!h)
        return RENDERER_ERROR_FATAL;
    std::lock_guard<std::mutex> lock(h->mutex);
    if (!data || len == 0 || len > 8u * 1024u * 1024u || (flags & ~7u)) {
        StoreError(h, "Invalid input length or decode flags");
        return RENDERER_ERROR_FATAL;
    }
    const bool flush = (flags & RENDERER_DECODE_FLUSH) != 0;
    const bool reference_only = (flags & RENDERER_DECODE_REFERENCE_ONLY) != 0;
    if (!reference_only && (!frame_id || (!flush && frame_id <= h->last_decoded_id))) {
        StoreError(h, "frame_id must be nonzero and strictly increasing");
        return RENDERER_ERROR_FATAL;
    }
    if (flush) {
        ClearQueued(h, true);
        h->decoder.Flush();
        h->last_decoded_id = 0;
    }
    AVFrame *frame = h->decode_frame;
    std::string error;
    const auto start = std::chrono::steady_clock::now();
    int result = h->decoder.Decode(data, len, (flags & RENDERER_DECODE_KEYFRAME) != 0, frame, error);
    const auto elapsed =
        std::chrono::duration_cast<std::chrono::microseconds>(std::chrono::steady_clock::now() - start)
            .count();
    if (result < 0) {
        // FFmpeg reports a lost device as an ordinary decode error.
        if (h->presenter.DeviceRemoved(error))
            result = RENDERER_ERROR_FATAL;
        StoreError(h, error);
        av_frame_unref(frame);
        return result;
    }
    h->decode_us.fetch_add(static_cast<uint64_t>(elapsed), std::memory_order_relaxed);
    h->decoded.fetch_add(1, std::memory_order_relaxed);
    h->hw_active.store(1, std::memory_order_relaxed);
    h->stream_width.store(static_cast<uint32_t>(frame->width), std::memory_order_relaxed);
    h->stream_height.store(static_cast<uint32_t>(frame->height), std::memory_order_relaxed);
    if (reference_only) {
        h->dropped.fetch_add(1, std::memory_order_relaxed);
        av_frame_unref(frame);
        return 0;
    }
    h->last_decoded_id = frame_id;
    if (h->count == h->queued.size()) {
        RemovePrefix(h, 1, true);
    }
    av_frame_unref(h->queued[h->count]);
    av_frame_move_ref(h->queued[h->count], frame);
    h->ids[h->count] = frame_id;
    ++h->count;
    return 0;
}

extern "C" FA_API int RendererPresent(RendererHandle *h, uint64_t frame_id) {
    if (!h)
        return RENDERER_ERROR_FATAL;
    std::lock_guard<std::mutex> lock(h->mutex);
    if (frame_id == 0) {
        if (!h->last_presented || !h->last_presented->data[0])
            return 0;
        return PresentFrame(h, h->last_presented, false, 0);
    }
    size_t index = h->count;
    for (size_t i = 0; i < h->count; ++i)
        if (h->ids[i] == frame_id) {
            index = i;
            break;
        }
    if (index == h->count) {
        StoreError(h, "Unknown or already presented frame_id");
        return RENDERER_ERROR_FATAL;
    }
    RemovePrefix(h, index, true);
    return PresentFrame(h, h->queued[0], true, 0);
}

extern "C" FA_API int RendererDecodeAndPresent(RendererHandle *h, const uint8_t *data, uint32_t len,
                                               uint64_t id, uint32_t flags) {
    int rc = RendererDecode(h, data, len, id, flags);
    if (rc < 0 || (flags & RENDERER_DECODE_REFERENCE_ONLY))
        return rc;
    return RendererPresent(h, id);
}

extern "C" FA_API int RendererResize(RendererHandle *h, uint32_t width, uint32_t height) {
    if (!h)
        return RENDERER_ERROR_FATAL;
    std::string error;
    return h->presenter.Resize(width, height, error) < 0 ? RENDERER_ERROR_FATAL : 0;
}

extern "C" FA_API void RendererGetStats(const RendererHandle *h, RendererStats *out) {
    if (!h || !out)
        return;
    const uint64_t decoded = h->decoded.load(std::memory_order_relaxed);
    const uint64_t presented = h->presented.load(std::memory_order_relaxed);
    const uint64_t dt = h->decode_us.load(std::memory_order_relaxed),
                   pt = h->present_us.load(std::memory_order_relaxed);
    *out = RendererStats{decoded,
                         presented,
                         h->dropped.load(std::memory_order_relaxed),
                         dt,
                         pt,
                         decoded ? static_cast<double>(dt) / static_cast<double>(decoded) / 1000.0 : 0.0,
                         presented ? static_cast<double>(pt) / static_cast<double>(presented) / 1000.0 : 0.0,
                         h->stream_width.load(std::memory_order_relaxed),
                         h->stream_height.load(std::memory_order_relaxed),
                         h->hw_active.load(std::memory_order_relaxed),
                         0};
}

extern "C" FA_API int RendererLastError(const RendererHandle *h, char *err_buf, int err_buf_len) {
    if (!h)
        return RENDERER_ERROR_FATAL;
    std::lock_guard<std::mutex> lock(h->mutex);
    return CopyError(h->error, err_buf, err_buf_len);
}

extern "C" FA_API void RendererDestroy(RendererHandle *h) {
    if (!h)
        return;
    {
        std::lock_guard<std::mutex> lock(h->mutex);
        ClearQueued(h, false);
    }
    delete h;
}
