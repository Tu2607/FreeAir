#pragma once

#ifndef NOMINMAX
#define NOMINMAX
#endif
#include <Windows.h>
#include <d3d11.h>
#include <d3d11_1.h>
#include <d3d11_4.h>
#include <dxgi1_5.h>
#include <cstdint>
#include <atomic>
#include <string>

class D3D11Presenter {
  public:
    D3D11Presenter() = default;
    ~D3D11Presenter();
    D3D11Presenter(const D3D11Presenter &) = delete;
    D3D11Presenter &operator=(const D3D11Presenter &) = delete;

    bool Initialize(HWND hwnd, bool vsync, bool integer_scale, std::string &error);
    int Resize(uint32_t width, uint32_t height, std::string &error);
    int Present(ID3D11Texture2D *texture, uint32_t slice, uint32_t visible_width, uint32_t visible_height,
                std::string &error);
    // Appends the reason to error if the device has been removed or reset.
    bool DeviceRemoved(std::string &error) const;
    bool minimized() const noexcept { return minimized_; }
    ID3D11Device *device() const noexcept { return device_; }
    ID3D11DeviceContext *context() const noexcept { return context_; }
    void Release() noexcept;

  private:
    bool CreateProcessor(uint32_t width, uint32_t height, std::string &error);
    void ReleaseProcessor() noexcept;
    bool ApplyPendingResize(std::string &error);
    void SetError(std::string &error, const char *operation, HRESULT hr);

    HWND hwnd_ = nullptr;
    ID3D11Device *device_ = nullptr;
    ID3D11DeviceContext *context_ = nullptr;
    ID3D11VideoDevice *video_device_ = nullptr;
    ID3D11VideoContext *video_context_ = nullptr;
    ID3D11VideoContext1 *video_context1_ = nullptr;
    IDXGISwapChain1 *swap_chain_ = nullptr;
    ID3D11VideoProcessorEnumerator *enumerator_ = nullptr;
    ID3D11VideoProcessor *processor_ = nullptr;
    DXGI_FORMAT output_format_ = DXGI_FORMAT_B8G8R8A8_UNORM;
    std::atomic<uint64_t> pending_size_{UINT64_MAX};
    UINT width_ = 0;
    UINT height_ = 0;
    bool minimized_ = false;
    bool vsync_ = false;
    bool integer_scale_ = true;
    bool tearing_supported_ = false;
    uint32_t source_width_ = 0;
    uint32_t source_height_ = 0;
};
