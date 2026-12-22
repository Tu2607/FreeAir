#define NOMINMAX
#include <windows.h>
#include "renderer_api.h"
#include "annexb_splitter.hpp"
#include <algorithm>
#include <atomic>
#include <charconv>
#include <cstdio>
#include <fstream>
#include <memory>
#include <stdexcept>
#include <string>
#include <thread>

namespace {
using Bytes = std::vector<uint8_t>;
struct Options {
    int fps = 60;
    bool stress = false, fullscreen = false, loop = false, test = false;
    RendererConfig config{0, 0, RENDERER_CODEC_HEVC, 10, 0, 1};
} options;

constexpr UINT attach = WM_APP + 1, show = WM_APP + 2, done = WM_APP + 3, resized = WM_APP + 4;
std::atomic<bool> sizes_drained{false};
std::atomic<bool> stop{false}, redraw{false};
// UI thread only. Synchronous attach/detach brackets all WM_SIZE callbacks.
RendererHandle *target = nullptr;
RECT windowed{};
bool fullscreen = false;

void SetMode(HWND window, bool full) {
    MONITORINFO monitor{};
    monitor.cbSize = sizeof monitor;
    GetMonitorInfoW(MonitorFromWindow(window, MONITOR_DEFAULTTONEAREST), &monitor);
    if (full && !fullscreen && IsWindowVisible(window))
        GetWindowRect(window, &windowed);
    fullscreen = full;
    const RECT r = full ? monitor.rcMonitor : windowed;
    SetWindowLongPtrW(window, GWL_STYLE, (full ? WS_POPUP : WS_OVERLAPPEDWINDOW) | WS_VISIBLE);
    SetWindowPos(window, nullptr, r.left, r.top, r.right - r.left, r.bottom - r.top,
                 SWP_FRAMECHANGED | SWP_NOZORDER | SWP_SHOWWINDOW);
}

LRESULT CALLBACK WindowProc(HWND w, UINT msg, WPARAM a, LPARAM b) {
    switch (msg) {
    case resized:
        sizes_drained = true;
        return 0;
    case attach:
        target = reinterpret_cast<RendererHandle *>(b);
        return 0;
    case show: {
        MONITORINFO m{};
        m.cbSize = sizeof m;
        GetMonitorInfoW(MonitorFromWindow(w, MONITOR_DEFAULTTONEAREST), &m);
        RECT r{0, 0, static_cast<LONG>(a), static_cast<LONG>(b)};
        const bool fits = r.right <= m.rcMonitor.right - m.rcMonitor.left &&
                          r.bottom <= m.rcMonitor.bottom - m.rcMonitor.top;
        AdjustWindowRectExForDpi(&r, WS_OVERLAPPEDWINDOW, FALSE, 0, GetDpiForWindow(w));
        const RECT work = m.rcWork;
        const LONG width = std::min(r.right - r.left, work.right - work.left);
        const LONG height = std::min(r.bottom - r.top, work.bottom - work.top);
        windowed = {work.left, work.top, work.left + width, work.top + height};
        SetMode(w, options.fullscreen || (fits && (width < r.right - r.left || height < r.bottom - r.top)));
        return 0;
    }
    case WM_SIZE:
        if (target)
            RendererResize(target, LOWORD(b), HIWORD(b));
        redraw = true;
        return 0;
    case WM_PAINT:
        ValidateRect(w, nullptr);
        redraw = true;
        return 0;
    case WM_KEYDOWN:
    case WM_SYSKEYDOWN:
        if (a == VK_ESCAPE) {
            stop = true;
            return 0;
        }
        if (a == VK_F11 || (a == VK_RETURN && (b & (1L << 29)))) {
            if (!(b & (1L << 30)))
                SetMode(w, !fullscreen);
            return 0;
        }
        break;
    case WM_CLOSE:
        stop = true;
        return 0;
    case done:
        DestroyWindow(w);
        PostQuitMessage(0);
        return 0;
    }
    return DefWindowProcW(w, msg, a, b);
}

void Require(bool condition, const char *message) {
    if (!condition)
        throw std::runtime_error(message);
}

RendererStats Stats(RendererHandle *h) {
    RendererStats s{};
    RendererGetStats(h, &s);
    return s;
}

int Check(RendererHandle *h, int result) {
    if (result < 0) {
        char error[512]{};
        RendererLastError(h, error, sizeof error);
        throw std::runtime_error(error[0] ? error : "Renderer operation failed");
    }
    return result;
}

double Seconds() {
    static const auto frequency = [] {
        LARGE_INTEGER n{};
        QueryPerformanceFrequency(&n);
        return static_cast<double>(n.QuadPart);
    }();
    LARGE_INTEGER now{};
    QueryPerformanceCounter(&now);
    return static_cast<double>(now.QuadPart) / frequency;
}

bool IsIDR(const Bytes &bytes) {
    for (size_t i = 2; i + 1 < bytes.size(); ++i) {
        if (!bytes[i - 2] && !bytes[i - 1] && bytes[i] == 1) {
            const int type = (bytes[i + 1] >> 1) & 63;
            if (type <= 31)
                return type == 19 || type == 20;
        }
    }
    return false;
}

void TestControls(RendererHandle *h, const Bytes &first, const RendererStats &s) {
    constexpr uint32_t restart = RENDERER_DECODE_FLUSH | RENDERER_DECODE_KEYFRAME;
    const auto size = static_cast<uint32_t>(first.size());
    Require(RendererDecode(h, first.data(), 0, 1, 0) == RENDERER_ERROR_FATAL &&
                RendererDecode(h, first.data(), 8388609, 1, 0) == RENDERER_ERROR_FATAL &&
                RendererPresent(h, UINT64_MAX) == RENDERER_ERROR_FATAL,
            "Invalid input is not a fatal error");
    Require(RendererConfigureStream(h, 2561, 1440) == RENDERER_ERROR_FATAL,
            "Oversized config is not a fatal error");
    Check(h, RendererConfigureStream(h, s.stream_width == 2 ? 4 : 2, s.stream_height));
    Require(RendererDecode(h, first.data(), size, 1, restart) == RENDERER_ERROR_FATAL,
            "Dimension mismatch is not a fatal error");
    Check(h, RendererConfigureStream(h, s.stream_width, s.stream_height));
    const uint8_t junk[]{1, 2, 3, 4};
    Require(RendererDecode(h, junk, sizeof junk, 1, restart) == RENDERER_ERROR_RECOVERABLE,
            "Corrupt input is not a recoverable error");
    Check(h, RendererDecode(h, first.data(), size, 1, restart));
    Require(RendererDecode(h, first.data(), size, 0, restart) < 0, "Zero frame ID accepted on flush");
    Require(RendererPresent(nullptr, 0) == RENDERER_ERROR_FATAL, "Missing renderer is not a fatal error");
    Require(RendererResize(h, UINT32_MAX, UINT32_MAX) == RENDERER_ERROR_FATAL, "Resize sentinel accepted");
    Check(h, RendererResize(h, 0, 0));
    Require(RendererPresent(h, 1) == 1, "Minimized frame lost");
    Check(h, RendererResize(h, 640, 360));
    Require(Check(h, RendererPresent(h, 1)) == 0, "Restore failed");
    Check(h, RendererResize(h, 800, 600));
    const auto before = Stats(h);
    Require(Check(h, RendererPresent(h, 0)) == 0 && Stats(h).frames_presented == before.frames_presented,
            "Idle redraw failed");
    Check(h, RendererDecode(h, first.data(), size, 2, restart));
    Check(h, RendererDecode(h, first.data(), size, 3, restart));
    Require(RendererPresent(h, 2) < 0, "Flushed picture still queued");
    Check(h, RendererPresent(h, 3));
}

void Stress(HWND w, RendererHandle *h, const char *native) {
    struct Clip {
        const char *path;
        uint32_t width, height;
        std::vector<Bytes> units;
    };
    Clip clips[] = {{native, 2560, 1440, {}}, {"1080p.h265", 1920, 1080, {}}, {"720p.h265", 1280, 720, {}}};
    for (auto &clip : clips) {
        std::ifstream input(clip.path, std::ios::binary);
        freeair::AnnexBAccessUnitSplitter splitter;
        while (clip.units.size() < 9) {
            uint8_t chunk[65536];
            input.read(reinterpret_cast<char *>(chunk), sizeof chunk);
            Require(input.gcount() > 0 && splitter.Push(chunk, static_cast<size_t>(input.gcount()), clip.units),
                    "Need nine complete pictures per recording");
        }
        Require(IsIDR(clip.units.front()), "Expected initial IDR");
        for (size_t i = 1; i < 9; ++i)
            Require(!IsIDR(clip.units[i]), "Need eight dependent pictures after IDR");
    }

    SendMessageW(w, show, 2560, 1440);
    constexpr uint32_t restart = RENDERER_DECODE_FLUSH | RENDERER_DECODE_KEYFRAME;
    uint64_t id = 0;
    for (int step = 0; step <= 60; ++step) {
        Require(!stop, "Stress test interrupted");
        const auto &clip = clips[step % 3];
        Check(h, RendererConfigureStream(h, clip.width, clip.height));
        if (step) {
            Require(RendererPresent(h, id) < 0, "Old candidate survived reconfiguration");
            Require(Check(h, RendererPresent(h, 0)) == 0, "Lost redraw across configuration");
        }
        const auto decode = [&](size_t i, uint32_t flags) {
            const auto &au = clip.units[i];
            Check(h, RendererDecode(h, au.data(), static_cast<uint32_t>(au.size()), ++id, flags));
        };
        decode(0, restart);
        const auto before = Stats(h);
        Require(before.hw_accelerated && before.stream_width == clip.width && before.stream_height == clip.height,
                "Unexpected hardware output");
        Require(Check(h, RendererPresent(h, id)) == 0, "Cannot present initial IDR");
        Check(h, RendererResize(h, 0, 0));
        for (size_t i = 1; i <= 3; ++i)
            decode(i, 0);
        Require(RendererPresent(h, id - 2) == 1, "Minimize failed");
        // Keep all three candidates plus the redraw picture while advancing decoder references.
        for (size_t i = 4; i <= 7; ++i)
            decode(i, RENDERER_DECODE_REFERENCE_ONLY);
        const auto oldest = id - 6;
        decode(8, 0);
        Require(RendererPresent(h, oldest) < 0, "Oldest candidate was not evicted");
        Check(h, RendererResize(h, clip.width, clip.height));
        Require(Check(h, RendererPresent(h, 0)) == 0, "Idle redraw failed");
        Require(Check(h, RendererPresent(h, oldest + 1)) == 0, "Surviving candidate lost");
        const auto full = Stats(h);
        Require(full.frames_dropped == before.frames_dropped + 5 &&
                    full.frames_presented == before.frames_presented + 2, "Unexpected pressure counters");
        const auto stale = id;
        decode(0, restart);
        Require(RendererPresent(h, stale) < 0, "Queued frame survived flush");
        Require(Check(h, RendererPresent(h, 0)) == 0 && Check(h, RendererPresent(h, id)) == 0,
                "Recovery presentation failed");
        decode(1, 0); // Leave a candidate for the next reconfiguration.
        std::printf("step %d %ux%u pressure and recovery OK\n", step, clip.width, clip.height);
        std::fflush(stdout);
        Sleep(300);
    }
    std::puts("PASS stress");
}

void Play(HWND w, RendererHandle *h, const char *path) {
    Bytes first, caller;
    caller.reserve(freeair::kMaxAccessUnitBytes);
    uint64_t id = 0, pending = 0, dependent = 0;
    RendererStats previous{};
    double start = Seconds(), report = start;
    auto print_stats = [&](double now) {
        const auto s = Stats(h);
        const auto decoded = s.frames_decoded - previous.frames_decoded;
        const auto presented = s.frames_presented - previous.frames_presented;
        if (!decoded || now <= report)
            return;
        const auto average_ms = [](uint64_t us, uint64_t count) {
            return count ? static_cast<double>(us) / static_cast<double>(count) / 1000.0 : 0.0;
        };
        std::printf("%.1f fps | decode %.3f ms | present %.3f ms | decoded %llu presented %llu "
                    "dropped %llu hw %u %ux%u\n",
                    static_cast<double>(presented) / (now - report),
                    average_ms(s.decode_time_us - previous.decode_time_us, decoded),
                    average_ms(s.present_time_us - previous.present_time_us, presented), s.frames_decoded,
                    s.frames_presented, s.frames_dropped, s.hw_accelerated, s.stream_width, s.stream_height);
        previous = s;
        report = now;
    };
    do {
        std::ifstream file(path, std::ios::binary);
        Require(file.good(), "Cannot open recording");
        freeair::AnnexBAccessUnitSplitter splitter;
        bool restart = true;
        while (!stop && !file.eof()) {
            uint8_t chunk[65536];
            file.read(reinterpret_cast<char *>(chunk), sizeof chunk);
            Require(!file.bad() && (!file.fail() || file.eof()), "Recording read failed");
            std::vector<Bytes> units;
            Require(splitter.Push(chunk, static_cast<size_t>(file.gcount()), units) &&
                        (!file.eof() || splitter.Finish(units)),
                    "Invalid Annex-B or picture over 8 MiB");
            for (const auto &au : units) {
                if (stop)
                    break;
                const bool key = IsIDR(au);
                Require(!restart || key, "Recording must start with an IDR");
                if (!id)
                    first = au;
                else if (options.test && !key && dependent == id - 1)
                    ++dependent;
                ++id;
                uint32_t flags = key ? RENDERER_DECODE_KEYFRAME : 0;
                if (restart)
                    flags |= RENDERER_DECODE_FLUSH;
                restart = false;
                if (options.test && id <= 3)
                    flags |= RENDERER_DECODE_REFERENCE_ONLY;
                caller.assign(au.begin(), au.end());
                Check(h, RendererDecode(h, caller.data(), static_cast<uint32_t>(caller.size()), id, flags));
                if (options.test)
                    std::fill(caller.begin(), caller.end(), 0xaa);
                if (id == 1) {
                    auto s = Stats(h);
                    Require(s.hw_accelerated == 1, "No hardware decode");
                    SendMessageW(w, show, s.stream_width, s.stream_height);
                    start = report = Seconds();
                }
                if (options.test) {
                    if (id <= 30)
                        Sleep(25);
                    if (id <= 4)
                        continue; // Three reference-only frames and one queued skip.
                    if (id > 5 && id <= 20)
                        Require(PostMessageW(w, WM_SIZE, SIZE_RESTORED, MAKELPARAM(640 + id, 360)) != 0,
                                "Cannot post test resize");
                } else {
                    const double due = start + static_cast<double>(id - 1) / options.fps;
                    while (!stop && Seconds() < due)
                        Sleep(1);
                }
                pending = Check(h, RendererPresent(h, id)) ? id : 0;
                if (options.test && id == 5) {
                    const auto s = Stats(h);
                    Require(dependent == 4 && s.frames_decoded == 5 && s.frames_presented == 1 &&
                                s.frames_dropped == 4,
                            "Need an IDR and four dependent pictures with 4 drops");
                }
                const double now = Seconds();
                if (now - report >= 1)
                    print_stats(now);
            }
        }
    } while (!stop && options.loop);
    if (!options.loop)
        print_stats(Seconds());
    if (options.test) {
        Require(!stop && id >= 5, "Need five frames or more for self-test");
        // A sent message can overtake posted WM_SIZEs. Post a marker to the
        // same queue and wait until the UI has handled all earlier resizes.
        Require(PostMessageW(w, resized, 0, 0) != 0, "Cannot post resize barrier");
        const double deadline = Seconds() + 5;
        while (!sizes_drained && !stop && Seconds() < deadline)
            Sleep(1);
        Require(sizes_drained && !stop, "UI did not complete resize sequence");
        TestControls(h, first, Stats(h));
        PostMessageW(w, WM_SIZE, SIZE_RESTORED, MAKELPARAM(800, 600));
        PostMessageW(w, WM_CLOSE, 0, 0);
        return;
    }
    while (!stop) {
        if (redraw.exchange(false) || pending) {
            if (!Check(h, RendererPresent(h, pending)))
                pending = 0;
        }
        Sleep(16);
    }
}

void Run(HWND w, const char *path) {
    char err[512]{};
    if (options.test) {
        for (int test = 0; test < 3; ++test) {
            auto invalid = options.config;
            if (!test)
                invalid.codec_id = 99;
            if (test == 1)
                invalid.bit_depth = 8;
            if (test == 2) {
                invalid.width = 2562;
                invalid.height = 1440;
            }
            auto *bad = RendererCreate(w, &invalid, err, sizeof err);
            if (bad)
                RendererDestroy(bad);
            Require(!bad, "Invalid renderer config accepted");
        }
    }
    auto destroy = [w](RendererHandle *h) {
        SendMessageW(w, attach, 0, 0);
        RendererDestroy(h);
    };
    std::unique_ptr<RendererHandle, decltype(destroy)> renderer(
        RendererCreate(w, &options.config, err, sizeof err), destroy);
    Require(renderer != nullptr, err);
    SendMessageW(w, attach, 0, reinterpret_cast<LPARAM>(renderer.get()));
    if (options.stress)
        Stress(w, renderer.get(), path);
    else
        Play(w, renderer.get(), path);
}
} // namespace

int main(int argc, char **argv) {
    if (argc < 2) {
        std::fprintf(stderr, "Usage: renderer_smoke recording.h265 [--fps 60] [--vsync] [--stretch] "
                             "[--fullscreen] [--loop] [--self-test] [--stress]\n");
        return 2;
    }
    for (int i = 2; i < argc; ++i) {
        const std::string arg = argv[i];
        if (arg == "--fullscreen")
            options.fullscreen = true;
        else if (arg == "--stress")
            options.stress = true;
        else if (arg == "--loop")
            options.loop = true;
        else if (arg == "--self-test")
            options.test = true;
        else if (arg == "--vsync")
            options.config.vsync = 1;
        else if (arg == "--stretch")
            options.config.integer_scale = 0;
        else if (arg == "--fps" && i + 1 < argc) {
            const std::string fps = argv[++i];
            const auto parsed = std::from_chars(fps.data(), fps.data() + fps.size(), options.fps);
            if (parsed.ec != std::errc{} || parsed.ptr != fps.data() + fps.size() || options.fps < 1 ||
                options.fps > 60)
                return 2;
        } else
            return 2;
    }
    if ((options.test && options.loop) || (options.stress && (options.test || options.loop)))
        return 2;
    if (options.test)
        options.config.vsync = 1;
    if (!SetProcessDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2))
        return 1;
    WNDCLASSW wc{};
    wc.hInstance = GetModuleHandleW(nullptr);
    wc.lpfnWndProc = WindowProc;
    wc.lpszClassName = L"FreeAirSmoke";
    wc.hCursor = LoadCursorW(nullptr, MAKEINTRESOURCEW(32512));
    if (!RegisterClassW(&wc))
        return 1;
    HWND w = CreateWindowW(wc.lpszClassName, L"FreeAir renderer", WS_OVERLAPPEDWINDOW, CW_USEDEFAULT,
                           CW_USEDEFAULT, 800, 600, nullptr, nullptr, wc.hInstance, nullptr);
    if (!w)
        return 1;
    int result = 0;
    std::thread worker([&] {
        try {
            Run(w, argv[1]);
        } catch (const std::exception &e) {
            std::fprintf(stderr, "%s\n", e.what());
            result = 1;
        }
        PostMessageW(w, done, 0, 0);
    });
    MSG msg{};
    while (GetMessageW(&msg, nullptr, 0, 0) > 0) {
        TranslateMessage(&msg);
        DispatchMessageW(&msg);
    }
    worker.join();
    if (!result && options.test)
        std::puts("PASS self-test hw_accelerated=1");
    return result;
}
