// C interface between internal/capture and its ScreenCaptureKit and
// VideoToolbox bridge in capture_darwin.m.
#pragma once

#include <stddef.h>
#include <stdint.h>

enum {
    FAErrorLen = 256,
    FAMaxDisplays = 16,
    FAMaxParams = 8,
    FAMaxPictureBytes = 8 << 20,  // proto.MaxPictureBytes
};

// Pipeline events and actions; pacer.go uses the same values.
enum { FAEventCaptured = 0, FAEventRefresh = 1, FAEventEncoded = 2 };
enum { FAActionNone = 0, FAActionSubmit = 1, FAActionSubmitIDR = 2 };

// Encoder statuses besides VideoToolbox errors; capture.go uses the same values.
enum { FAStatusDropped = 1, FAStatusNoData = 2, FAStatusTooLarge = 3 };

typedef struct {
    uint32_t id;
    int32_t width;  // physical pixels
    int32_t height;
    int32_t main;
} FADisplay;

// faCheckAccess returns 1 when Screen Recording is allowed. Otherwise it asks
// macOS to show the permission prompt and returns 0.
int faCheckAccess(void);

// faScreenLocked returns 0 only if this login session is certainly on the screen
// and unlocked.
int faScreenLocked(void);

// faDisplays fills out with the main display first and returns the count,
// or -1 with err set. The count is 0 if macOS has no display to list. err must
// start empty. The lookup waits at most limitNs for macOS. If content is not
// NULL it receives the lookup for faStart; free it with faReleaseContent.
int faDisplays(int64_t limitNs, FADisplay *out, int max, void **content, char *err);
void faReleaseContent(void *content);

// faStart prepares encoding and requests asynchronous capture of a display
// from content. It returns an opaque capture, or NULL with err set. Callbacks
// into Go identify the capture by handle.
void *faStart(uintptr_t handle, void *content, uint32_t displayID, int32_t width, int32_t height, int32_t scale, int32_t fps,
              int32_t bitrateMbps, char *err);

// faRefresh asks for a forced IDR of the latest capture.
void faRefresh(void *capture);

// faStop stops capture and encoding and frees the capture. Late startup
// completion only stops the stream.
void faStop(void *capture);
