#include "d3d11_presenter.hpp"

#include <algorithm>
#include <cmath>
#include <cstdio>
#include <dxgi1_6.h>
#include <d3d11sdklayers.h>
#include <new>

namespace {
template <typename T> void SafeRelease(T *&value) {
    if (value) {
        value->Release();
        value = nullptr;
    }
}
} // namespace

D3D11Presenter::~D3D11Presenter() { Release(); }

void D3D11Presenter::SetError(std::string &error, const char *operation, HRESULT hr) {
    char buffer[256]{};
    std::snprintf(buffer, sizeof(buffer), "%s failed (HRESULT 0x%08lx)", operation,
                  static_cast<unsigned long>(hr));
    error = buffer;
    DeviceRemoved(error);
}

bool D3D11Presenter::DeviceRemoved(std::string &error) const {
    const HRESULT reason = device_ ? device_->GetDeviceRemovedReason() : S_OK;
    if (SUCCEEDED(reason))
        return false;
    char buffer[64]{};
    std::snprintf(buffer, sizeof(buffer), "; device removal reason 0x%08lx",
                  static_cast<unsigned long>(reason));
    error += buffer;
    return true;
}

bool D3D11Presenter::Initialize(HWND hwnd, bool vsync, bool integer_scale, std::string &error) {
    hwnd_ = hwnd;
    vsync_ = vsync;
    integer_scale_ = integer_scale;
    UINT flags = D3D11_CREATE_DEVICE_VIDEO_SUPPORT;
#if defined(_DEBUG)
    flags |= D3D11_CREATE_DEVICE_DEBUG;
#endif
    const D3D_FEATURE_LEVEL levels[] = {D3D_FEATURE_LEVEL_11_1, D3D_FEATURE_LEVEL_11_0};
    D3D_FEATURE_LEVEL selected{};
    HRESULT hr = D3D11CreateDevice(nullptr, D3D_DRIVER_TYPE_HARDWARE, nullptr, flags, levels, 2,
                                   D3D11_SDK_VERSION, &device_, &selected, &context_);
    if (hr == E_INVALIDARG) {
        hr = D3D11CreateDevice(nullptr, D3D_DRIVER_TYPE_HARDWARE, nullptr, flags, levels + 1, 1,
                               D3D11_SDK_VERSION, &device_, &selected, &context_);
    }
#if defined(_DEBUG)
    if (hr == DXGI_ERROR_SDK_COMPONENT_MISSING) {
        flags &= ~D3D11_CREATE_DEVICE_DEBUG;
        hr = D3D11CreateDevice(nullptr, D3D_DRIVER_TYPE_HARDWARE, nullptr, flags, levels, 2,
                               D3D11_SDK_VERSION, &device_, &selected, &context_);
        if (hr == E_INVALIDARG)
            hr = D3D11CreateDevice(nullptr, D3D_DRIVER_TYPE_HARDWARE, nullptr, flags, levels + 1, 1,
                                   D3D11_SDK_VERSION, &device_, &selected, &context_);
    }
#endif
    if (FAILED(hr)) {
        SetError(error, "D3D11CreateDevice (hardware video)", hr);
        return false;
    }

    ID3D11Multithread *multithread = nullptr;
    hr = context_->QueryInterface(__uuidof(ID3D11Multithread), reinterpret_cast<void **>(&multithread));
    if (FAILED(hr)) {
        SetError(error, "QueryInterface(ID3D11Multithread)", hr);
        return false;
    }
    multithread->SetMultithreadProtected(TRUE);
    multithread->Release();
    hr = device_->QueryInterface(__uuidof(ID3D11VideoDevice), reinterpret_cast<void **>(&video_device_));
    if (FAILED(hr)) {
        SetError(error, "QueryInterface(ID3D11VideoDevice)", hr);
        return false;
    }
    hr = context_->QueryInterface(__uuidof(ID3D11VideoContext), reinterpret_cast<void **>(&video_context_));
    if (FAILED(hr)) {
        SetError(error, "QueryInterface(ID3D11VideoContext)", hr);
        return false;
    }
    context_->QueryInterface(__uuidof(ID3D11VideoContext1), reinterpret_cast<void **>(&video_context1_));

    IDXGIDevice *dxgi_device = nullptr;
    IDXGIAdapter *adapter = nullptr;
    IDXGIFactory2 *factory = nullptr;
    hr = device_->QueryInterface(__uuidof(IDXGIDevice), reinterpret_cast<void **>(&dxgi_device));
    if (SUCCEEDED(hr))
        hr = dxgi_device->GetAdapter(&adapter);
    if (SUCCEEDED(hr))
        hr = adapter->GetParent(__uuidof(IDXGIFactory2), reinterpret_cast<void **>(&factory));
    if (FAILED(hr)) {
        SetError(error, "Get DXGI factory", hr);
        SafeRelease(factory);
        SafeRelease(adapter);
        SafeRelease(dxgi_device);
        return false;
    }
    IDXGIFactory5 *factory5 = nullptr;
    BOOL allow_tearing = FALSE;
    tearing_supported_ =
        SUCCEEDED(factory->QueryInterface(__uuidof(IDXGIFactory5), reinterpret_cast<void **>(&factory5))) &&
        SUCCEEDED(factory5->CheckFeatureSupport(DXGI_FEATURE_PRESENT_ALLOW_TEARING, &allow_tearing,
                                                sizeof(allow_tearing))) &&
        allow_tearing;
    SafeRelease(factory5);
    RECT rc{};
    GetClientRect(hwnd_, &rc);
    width_ = static_cast<UINT>(std::max<LONG>(1, rc.right - rc.left));
    height_ = static_cast<UINT>(std::max<LONG>(1, rc.bottom - rc.top));
    UINT format_support = 0;
    if (SUCCEEDED(device_->CheckFormatSupport(DXGI_FORMAT_R10G10B10A2_UNORM, &format_support)) &&
        (format_support & D3D11_FORMAT_SUPPORT_DISPLAY) &&
        (format_support & D3D11_FORMAT_SUPPORT_VIDEO_PROCESSOR_OUTPUT))
        output_format_ = DXGI_FORMAT_R10G10B10A2_UNORM;
    DXGI_SWAP_CHAIN_DESC1 desc{};
    desc.Width = width_;
    desc.Height = height_;
    desc.Format = output_format_;
    desc.SampleDesc.Count = 1;
    desc.BufferUsage = DXGI_USAGE_RENDER_TARGET_OUTPUT;
    desc.BufferCount = 2;
    desc.Scaling = DXGI_SCALING_NONE;
    desc.SwapEffect = DXGI_SWAP_EFFECT_FLIP_DISCARD;
    desc.Flags = tearing_supported_ ? DXGI_SWAP_CHAIN_FLAG_ALLOW_TEARING : 0;
    hr = factory->CreateSwapChainForHwnd(device_, hwnd_, &desc, nullptr, nullptr, &swap_chain_);
    if (FAILED(hr) && desc.Format == DXGI_FORMAT_R10G10B10A2_UNORM && hr != DXGI_ERROR_DEVICE_REMOVED &&
        hr != DXGI_ERROR_DEVICE_RESET) {
        desc.Format = output_format_ = DXGI_FORMAT_B8G8R8A8_UNORM;
        hr = factory->CreateSwapChainForHwnd(device_, hwnd_, &desc, nullptr, nullptr, &swap_chain_);
    }
    const char *operation = "CreateSwapChainForHwnd";
    if (SUCCEEDED(hr)) {
        operation = "MakeWindowAssociation";
        hr = factory->MakeWindowAssociation(hwnd_, DXGI_MWA_NO_ALT_ENTER);
    }
    SafeRelease(factory);
    SafeRelease(adapter);
    SafeRelease(dxgi_device);
    if (FAILED(hr)) {
        SetError(error, operation, hr);
        return false;
    }
    IDXGISwapChain3 *swap_chain3 = nullptr;
    if (SUCCEEDED(swap_chain_->QueryInterface(__uuidof(IDXGISwapChain3),
                                              reinterpret_cast<void **>(&swap_chain3)))) {
        UINT support = 0;
        if (SUCCEEDED(
                swap_chain3->CheckColorSpaceSupport(DXGI_COLOR_SPACE_RGB_FULL_G22_NONE_P709, &support)) &&
            (support & DXGI_SWAP_CHAIN_COLOR_SPACE_SUPPORT_FLAG_PRESENT))
            swap_chain3->SetColorSpace1(DXGI_COLOR_SPACE_RGB_FULL_G22_NONE_P709);
        SafeRelease(swap_chain3);
    }
    return true;
}

void D3D11Presenter::ReleaseProcessor() noexcept {
    SafeRelease(processor_);
    SafeRelease(enumerator_);
}

bool D3D11Presenter::CreateProcessor(uint32_t width, uint32_t height, std::string &error) {
    ReleaseProcessor();
    D3D11_VIDEO_PROCESSOR_CONTENT_DESC content{};
    content.InputFrameFormat = D3D11_VIDEO_FRAME_FORMAT_PROGRESSIVE;
    content.InputWidth = width;
    content.InputHeight = height;
    content.OutputWidth = width_;
    content.OutputHeight = height_;
    content.InputFrameRate = {60, 1};
    content.OutputFrameRate = {60, 1};
    content.Usage = D3D11_VIDEO_USAGE_PLAYBACK_NORMAL;
    HRESULT hr = video_device_->CreateVideoProcessorEnumerator(&content, &enumerator_);
    if (FAILED(hr)) {
        SetError(error, "CreateVideoProcessorEnumerator", hr);
        return false;
    }
    UINT input_flags = 0, output_flags = 0;
    hr = enumerator_->CheckVideoProcessorFormat(DXGI_FORMAT_P010, &input_flags);
    if (SUCCEEDED(hr))
        hr = enumerator_->CheckVideoProcessorFormat(output_format_, &output_flags);
    if (FAILED(hr) || !(input_flags & D3D11_VIDEO_PROCESSOR_FORMAT_SUPPORT_INPUT) ||
        !(output_flags & D3D11_VIDEO_PROCESSOR_FORMAT_SUPPORT_OUTPUT)) {
        SetError(error, "Video processor lacks P010 input or RGB output support", FAILED(hr) ? hr : E_FAIL);
        ReleaseProcessor();
        return false;
    }
    hr = video_device_->CreateVideoProcessor(enumerator_, 0, &processor_);
    if (FAILED(hr)) {
        SetError(error, "CreateVideoProcessor", hr);
        return false;
    }
    source_width_ = width;
    source_height_ = height;
    video_context_->VideoProcessorSetStreamAutoProcessingMode(processor_, 0, FALSE);
    D3D11_VIDEO_PROCESSOR_COLOR_SPACE input_color{};
    input_color.YCbCr_Matrix = 1;
    input_color.Nominal_Range = D3D11_VIDEO_PROCESSOR_NOMINAL_RANGE_16_235;
    video_context_->VideoProcessorSetStreamColorSpace(processor_, 0, &input_color);
    D3D11_VIDEO_PROCESSOR_COLOR_SPACE output_color{};
    output_color.RGB_Range = 0;
    output_color.Nominal_Range = D3D11_VIDEO_PROCESSOR_NOMINAL_RANGE_0_255;
    video_context_->VideoProcessorSetOutputColorSpace(processor_, &output_color);
    D3D11_VIDEO_COLOR background{};
    background.RGBA.A = 1.0f;
    video_context_->VideoProcessorSetOutputBackgroundColor(processor_, FALSE, &background);
    RECT target{0, 0, static_cast<LONG>(width_), static_cast<LONG>(height_)};
    video_context_->VideoProcessorSetOutputTargetRect(processor_, TRUE, &target);
    if (video_context1_) {
        video_context1_->VideoProcessorSetStreamColorSpace1(processor_, 0,
                                                            DXGI_COLOR_SPACE_YCBCR_STUDIO_G22_LEFT_P709);
        video_context1_->VideoProcessorSetOutputColorSpace1(processor_,
                                                            DXGI_COLOR_SPACE_RGB_FULL_G22_NONE_P709);
    }
    return true;
}

int D3D11Presenter::Resize(uint32_t width, uint32_t height, std::string &) {
    // RECT uses signed LONG coordinates. This also reserves UINT64_MAX for idle.
    if (width > INT32_MAX || height > INT32_MAX)
        return -1;
    pending_size_.store((static_cast<uint64_t>(width) << 32) | height, std::memory_order_release);
    return 0;
}

bool D3D11Presenter::ApplyPendingResize(std::string &error) {
    const uint64_t size = pending_size_.exchange(UINT64_MAX, std::memory_order_acq_rel);
    if (size == UINT64_MAX)
        return true;
    const UINT w = static_cast<UINT>(size >> 32);
    const UINT h = static_cast<UINT>(size);
    if (w == 0 || h == 0) {
        minimized_ = true;
        return true;
    }
    minimized_ = false;
    if (w == width_ && h == height_)
        return true;
    ReleaseProcessor();
    HRESULT hr = swap_chain_
                     ? swap_chain_->ResizeBuffers(0, w, h, DXGI_FORMAT_UNKNOWN,
                                                  tearing_supported_ ? DXGI_SWAP_CHAIN_FLAG_ALLOW_TEARING : 0)
                     : E_POINTER;
    if (FAILED(hr)) {
        SetError(error, "ResizeBuffers", hr);
        return false;
    }
    width_ = w;
    height_ = h;
    return true;
}

int D3D11Presenter::Present(ID3D11Texture2D *texture, uint32_t slice, uint32_t visible_width,
                            uint32_t visible_height, std::string &error) {
    if (!ApplyPendingResize(error))
        return -1;
    if (minimized_ || !texture || !swap_chain_)
        return 1;
    D3D11_TEXTURE2D_DESC texture_desc{};
    texture->GetDesc(&texture_desc);
    if (texture_desc.Format != DXGI_FORMAT_P010 || slice >= texture_desc.ArraySize) {
        error = "Presenter received a non-P010 texture or out-of-range array slice";
        return -1;
    }
    if (!processor_ || source_width_ != texture_desc.Width || source_height_ != texture_desc.Height) {
        if (!CreateProcessor(texture_desc.Width, texture_desc.Height, error))
            return -1;
    }
    ID3D11Texture2D *back_buffer = nullptr;
    HRESULT hr =
        swap_chain_->GetBuffer(0, __uuidof(ID3D11Texture2D), reinterpret_cast<void **>(&back_buffer));
    if (FAILED(hr)) {
        SetError(error, "GetBuffer", hr);
        return -1;
    }
    D3D11_VIDEO_PROCESSOR_INPUT_VIEW_DESC input_desc{};
    input_desc.FourCC = 0;
    input_desc.ViewDimension = D3D11_VPIV_DIMENSION_TEXTURE2D;
    input_desc.Texture2D.MipSlice = 0;
    input_desc.Texture2D.ArraySlice = slice;
    ID3D11VideoProcessorInputView *input = nullptr;
    hr = video_device_->CreateVideoProcessorInputView(texture, enumerator_, &input_desc, &input);
    ID3D11VideoProcessorOutputView *output = nullptr;
    if (SUCCEEDED(hr)) {
        D3D11_VIDEO_PROCESSOR_OUTPUT_VIEW_DESC output_desc{};
        output_desc.ViewDimension = D3D11_VPOV_DIMENSION_TEXTURE2D;
        hr = video_device_->CreateVideoProcessorOutputView(back_buffer, enumerator_, &output_desc, &output);
    }
    back_buffer->Release();
    if (FAILED(hr)) {
        SafeRelease(input);
        SafeRelease(output);
        SetError(error, "CreateVideoProcessorView", hr);
        return -1;
    }

    RECT src{0, 0, static_cast<LONG>(visible_width), static_cast<LONG>(visible_height)};
    RECT dst{};
    if (integer_scale_ && width_ >= visible_width && height_ >= visible_height) {
        dst.left = static_cast<LONG>((width_ - visible_width) / 2);
        dst.top = static_cast<LONG>((height_ - visible_height) / 2);
        dst.right = dst.left + static_cast<LONG>(visible_width);
        dst.bottom = dst.top + static_cast<LONG>(visible_height);
    } else {
        const double scale = std::min(static_cast<double>(width_) / visible_width,
                                      static_cast<double>(height_) / visible_height);
        const LONG w = static_cast<LONG>(width_), h = static_cast<LONG>(height_);
        const LONG dw = std::clamp(std::lround(visible_width * scale), 1L, w);
        const LONG dh = std::clamp(std::lround(visible_height * scale), 1L, h);
        dst.left = (w - dw) / 2;
        dst.top = (h - dh) / 2;
        dst.right = dst.left + dw;
        dst.bottom = dst.top + dh;
    }
    video_context_->VideoProcessorSetStreamSourceRect(processor_, 0, TRUE, &src);
    video_context_->VideoProcessorSetStreamDestRect(processor_, 0, TRUE, &dst);
    D3D11_VIDEO_PROCESSOR_STREAM stream{};
    stream.Enable = TRUE;
    stream.pInputSurface = input;
    hr = video_context_->VideoProcessorBlt(processor_, output, 0, 1, &stream);
    SafeRelease(input);
    SafeRelease(output);
    if (FAILED(hr)) {
        SetError(error, "VideoProcessorBlt", hr);
        return -1;
    }
    const UINT sync = vsync_ ? 1 : 0;
    const UINT flags = (!vsync_ && tearing_supported_) ? DXGI_PRESENT_ALLOW_TEARING : 0;
    hr = swap_chain_->Present(sync, flags);
    if (hr == DXGI_STATUS_OCCLUDED)
        return 1;
    if (FAILED(hr)) {
        SetError(error, "SwapChain::Present", hr);
        return -1;
    }
    return 0;
}

void D3D11Presenter::Release() noexcept {
    ReleaseProcessor();
    SafeRelease(swap_chain_);
    SafeRelease(video_context1_);
    SafeRelease(video_context_);
    SafeRelease(video_device_);
    SafeRelease(context_);
#if defined(_DEBUG)
    if (device_) {
        ID3D11Debug *debug = nullptr;
        if (SUCCEEDED(device_->QueryInterface(__uuidof(ID3D11Debug), reinterpret_cast<void **>(&debug)))) {
            debug->ReportLiveDeviceObjects(D3D11_RLDO_DETAIL);
            debug->Release();
        }
    }
#endif
    SafeRelease(device_);
}
