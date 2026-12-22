#pragma once

#ifndef NOMINMAX
#define NOMINMAX
#endif
#include "hevc_pool.hpp"
#include <d3d11.h>
#include <cstdint>
#include <string>

extern "C" {
#include <libavcodec/avcodec.h>
#include <libavutil/hwcontext.h>
}

class HardwareDecoder {
  public:
    HardwareDecoder() = default;
    ~HardwareDecoder();
    HardwareDecoder(const HardwareDecoder &) = delete;
    HardwareDecoder &operator=(const HardwareDecoder &) = delete;

    bool Initialize(ID3D11Device *device, uint32_t width, uint32_t height, std::string &error);
    bool Configure(uint32_t width, uint32_t height, std::string &error);
    // Returns 0 or a RENDERER_ERROR code from renderer_api.h.
    int Decode(const uint8_t *data, uint32_t length, bool keyframe, AVFrame *output, std::string &error);
    void Flush();
    void Release() noexcept;
    uint32_t width() const noexcept { return width_; }
    uint32_t height() const noexcept { return height_; }

  private:
    static enum AVPixelFormat SelectFormat(AVCodecContext *context, const enum AVPixelFormat *formats);
    AVCodecContext *codec_ = nullptr;
    AVFrame *drain_frame_ = nullptr;
    AVPacket *packet_ = nullptr;
    AVBufferRef *device_context_ = nullptr;
    uint32_t expected_width_ = 0;
    uint32_t expected_height_ = 0;
    uint32_t width_ = 0;
    uint32_t height_ = 0;
    freeair::Pool pool_ = freeair::Pool::Undecided;
    bool format_valid_ = false;
    bool format_rejected_ = false;
#ifdef FA_POOL_TRACE
    bool report_pool_ = false;
#endif
};
