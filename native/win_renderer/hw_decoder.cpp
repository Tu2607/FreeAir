#include "hw_decoder.hpp"
#include "renderer_api.h"

#include <algorithm>
#include <cstdio>
#include <cstring>
#include <libavutil/error.h>
#include <libavutil/hwcontext_d3d11va.h>

namespace {
void AvError(std::string &error, const char *operation, int code) {
    char text[AV_ERROR_MAX_STRING_SIZE]{};
    av_strerror(code, text, sizeof(text));
    error = std::string(operation) + ": " + text;
}
} // namespace

HardwareDecoder::~HardwareDecoder() { Release(); }

bool HardwareDecoder::Initialize(ID3D11Device *device, uint32_t width, uint32_t height, std::string &error) {
    if (!device) {
        error = "D3D11 device is null";
        return false;
    }
    if (width > 2560 || height > 1440 || ((width == 0) != (height == 0))) {
        error = "Expected dimensions must be both zero or within 2560x1440";
        return false;
    }
    device_context_ = av_hwdevice_ctx_alloc(AV_HWDEVICE_TYPE_D3D11VA);
    if (!device_context_) {
        error = "FFmpeg D3D11VA is unavailable";
        return false;
    }
    auto *hw = reinterpret_cast<AVHWDeviceContext *>(device_context_->data);
    auto *d3d = static_cast<AVD3D11VADeviceContext *>(hw->hwctx);
    d3d->device = device;
    device->AddRef();
    int rc = av_hwdevice_ctx_init(device_context_);
    if (rc < 0) {
        AvError(error, "Initialize D3D11VA", rc);
        return false;
    }
    packet_ = av_packet_alloc();
    if (!packet_) {
        error = "Unable to allocate reusable FFmpeg packet";
        return false;
    }
    drain_frame_ = av_frame_alloc();
    if (!drain_frame_) {
        error = "Unable to allocate decoder drain frame";
        return false;
    }
    return Configure(width, height, error);
}

// A GOP flush retains HEVC parameter sets. A new configuration must start
// with a fresh format negotiation, including after a rejected stream.
bool HardwareDecoder::Configure(uint32_t width, uint32_t height, std::string &error) {
    const AVCodec *decoder = avcodec_find_decoder(AV_CODEC_ID_HEVC);
    if (!decoder) {
        error = "FFmpeg HEVC decoder is unavailable";
        return false;
    }
    auto *next = avcodec_alloc_context3(decoder);
    if (!next) {
        error = "Unable to allocate FFmpeg decoder context";
        return false;
    }
    next->hw_device_ctx = av_buffer_ref(device_context_);
    if (!next->hw_device_ctx) {
        avcodec_free_context(&next);
        error = "Unable to retain D3D11VA device context";
        return false;
    }
    next->get_format = SelectFormat;
    next->opaque = this;
    next->flags |= AV_CODEC_FLAG_LOW_DELAY;
    next->err_recognition |= AV_EF_EXPLODE;
    next->thread_count = 1;
    next->extra_hw_frames = 4;
    next->max_pixels = 2560LL * 1472LL;
    next->pkt_timebase = AVRational{1, 1000000};
    const int rc = avcodec_open2(next, decoder, nullptr);
    if (rc < 0) {
        avcodec_free_context(&next);
        AvError(error, "Open HEVC D3D11VA decoder", rc);
        return false;
    }
    avcodec_free_context(&codec_);
    codec_ = next;
    expected_width_ = width;
    expected_height_ = height;
    width_ = height_ = 0;
    pool_ = freeair::Pool::Undecided;
    format_valid_ = false;
    return true;
}

enum AVPixelFormat HardwareDecoder::SelectFormat(AVCodecContext *context, const enum AVPixelFormat *formats) {
    auto *self = static_cast<HardwareDecoder *>(context->opaque);
    if (!self)
        return AV_PIX_FMT_NONE;
    self->format_valid_ = false;
    self->format_rejected_ = true;
    if (context->width <= 0 || context->height <= 0 || context->width > 2560 ||
        context->height > 1440 || context->coded_width <= 0 || context->coded_height <= 0 ||
        context->coded_width > 2560 || context->coded_height > 1472 ||
        (self->expected_width_ && static_cast<uint32_t>(context->width) != self->expected_width_) ||
        (self->expected_height_ && static_cast<uint32_t>(context->height) != self->expected_height_) ||
        context->sw_pix_fmt != AV_PIX_FMT_YUV420P10LE)
        return AV_PIX_FMT_NONE;
    for (const enum AVPixelFormat *f = formats; *f != AV_PIX_FMT_NONE; ++f) {
        if (*f == AV_PIX_FMT_D3D11) {
            if (self->pool_ == freeair::Pool::Compact) {
                AVBufferRef *pool = nullptr;
                if (avcodec_get_hw_frames_parameters(context, context->hw_device_ctx, *f, &pool) < 0)
                    return AV_PIX_FMT_NONE;
                auto *frames = reinterpret_cast<AVHWFramesContext *>(pool->data);
                frames->initial_pool_size = 8;
                if (av_hwframe_ctx_init(pool) < 0) {
                    av_buffer_unref(&pool);
                    return AV_PIX_FMT_NONE;
                }
                context->hw_frames_ctx = pool;
            }
#ifdef FA_POOL_TRACE
            self->report_pool_ = true;
#endif
            self->format_valid_ = true;
            self->format_rejected_ = false;
            self->width_ = static_cast<uint32_t>(context->width);
            self->height_ = static_cast<uint32_t>(context->height);
            return *f;
        }
    }
    return AV_PIX_FMT_NONE;
}

int HardwareDecoder::Decode(const uint8_t *data, uint32_t length, bool keyframe, AVFrame *output,
                            std::string &error) {
    if (!codec_ || !output || !data || length == 0 || length > 8u * 1024u * 1024u) {
        error = "Invalid compressed access unit (expected 1..8388608 bytes)";
        return RENDERER_ERROR_FATAL;
    }
    if (!freeair::CheckPool(pool_, data, length)) {
        error = "HEVC reference requirements changed; reconfigure the stream";
        return RENDERER_ERROR_FATAL;
    }
    // A rejected hardware format fails on every IDR. Other FFmpeg failures mean
    // a damaged picture unless the caller finds that the device was lost.
    format_rejected_ = false;
    const auto failure = [&]() -> int {
        if (!format_rejected_)
            return RENDERER_ERROR_RECOVERABLE;
        error += "; no matching D3D11VA HEVC Main10 4:2:0 format";
        return RENDERER_ERROR_FATAL;
    };
    // A retained buffer belongs to FFmpeg until its last reference is released.
    // Allocate only the incoming picture and padding, without copying stale bytes.
    if (!packet_->buf || !av_buffer_is_writable(packet_->buf) ||
        packet_->buf->size < length + AV_INPUT_BUFFER_PADDING_SIZE) {
        av_packet_unref(packet_);
        const int allocated = av_new_packet(packet_, static_cast<int>(length));
        if (allocated < 0) {
            AvError(error, "Allocate HEVC packet", allocated);
            return RENDERER_ERROR_FATAL;
        }
    }
    std::memcpy(packet_->data, data, length);
    std::memset(packet_->data + length, 0, AV_INPUT_BUFFER_PADDING_SIZE);
    packet_->size = static_cast<int>(length);
    packet_->flags = keyframe ? AV_PKT_FLAG_KEY : 0;
    int rc = avcodec_send_packet(codec_, packet_);
    if (rc < 0) {
        AvError(error, "Submit HEVC access unit", rc);
        return failure();
    }
    rc = avcodec_receive_frame(codec_, output);
    if (rc < 0) {
        AvError(error, "Receive decoded HEVC frame", rc);
        return failure();
    }
    if ((output->flags & AV_FRAME_FLAG_CORRUPT) || output->decode_error_flags) {
        error = "Decoder flagged damaged HEVC picture";
        av_frame_unref(output);
        return RENDERER_ERROR_RECOVERABLE;
    }
    const int extra_rc = avcodec_receive_frame(codec_, drain_frame_);
    av_frame_unref(drain_frame_);
    if (extra_rc != AVERROR(EAGAIN)) {
        if (extra_rc >= 0)
            avcodec_flush_buffers(codec_);
        error = "Access unit produced multiple frames or decoder failed to drain";
        av_frame_unref(output);
        return RENDERER_ERROR_RECOVERABLE;
    }
    if (!format_valid_ || output->format != AV_PIX_FMT_D3D11 || !output->data[0]) {
        error = "Decoder returned a non-D3D11 frame";
        av_frame_unref(output);
        return RENDERER_ERROR_FATAL;
    }
    auto *texture = reinterpret_cast<ID3D11Texture2D *>(output->data[0]);
    D3D11_TEXTURE2D_DESC texture_desc{};
    texture->GetDesc(&texture_desc);
#ifdef FA_POOL_TRACE
    if (report_pool_) {
        std::fprintf(stderr, "Decoder array %u x %u, %u surfaces\n", texture_desc.Width, texture_desc.Height,
                     texture_desc.ArraySize);
        report_pool_ = false;
    }
#endif
    const uintptr_t slice = reinterpret_cast<uintptr_t>(output->data[1]);
    if (texture_desc.Format != DXGI_FORMAT_P010 || slice >= texture_desc.ArraySize) {
        error = "Decoded texture is not a valid P010 array slice";
        av_frame_unref(output);
        return RENDERER_ERROR_FATAL;
    }
    if (output->width <= 0 || output->height <= 0 || output->width > 2560 || output->height > 1440 ||
        (expected_width_ && static_cast<uint32_t>(output->width) != expected_width_) ||
        (expected_height_ && static_cast<uint32_t>(output->height) != expected_height_)) {
        error = "Decoded dimensions are invalid or differ from negotiated stream";
        av_frame_unref(output);
        return RENDERER_ERROR_FATAL;
    }
    if (output->crop_top != 0 || output->crop_left != 0) {
        error = "Unsupported nonzero top or left crop in decoded frame";
        av_frame_unref(output);
        return RENDERER_ERROR_FATAL;
    }
    width_ = static_cast<uint32_t>(output->width);
    height_ = static_cast<uint32_t>(output->height);
    return 0;
}

void HardwareDecoder::Flush() {
    if (codec_)
        avcodec_flush_buffers(codec_);
}

void HardwareDecoder::Release() noexcept {
    av_frame_free(&drain_frame_);
    if (packet_)
        av_packet_free(&packet_);
    if (codec_)
        avcodec_free_context(&codec_);
    if (device_context_)
        av_buffer_unref(&device_context_);
}
