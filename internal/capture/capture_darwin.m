// ScreenCaptureKit capture and VideoToolbox HEVC Main10 encoding for
// internal/capture. Pixels stay in IOSurface-backed buffers; only encoded
// samples reach Go. Capture, refresh and encoder-completion events are
// serialized on one dispatch queue, where the Go pacer decides submissions.
#import <CoreGraphics/CoreGraphics.h>
#import <CoreMedia/CoreMedia.h>
#import <CoreVideo/CoreVideo.h>
#import <Foundation/Foundation.h>
#import <IOKit/IOKitLib.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#import <VideoToolbox/VideoToolbox.h>
#include <stdatomic.h>
#include <stdio.h>
#include <time.h>

#include "_cgo_export.h"
#include "capture_darwin.h"

static uint64_t nowNs(void) { return clock_gettime_nsec_np(CLOCK_UPTIME_RAW); }

static int64_t micros(CMTime t) { return CMTimeConvertScale(t, 1000000, kCMTimeRoundingMethod_RoundHalfAwayFromZero).value; }

static void setError(char *err, NSString *message) { snprintf(err, FAErrorLen, "%s", message.UTF8String); }

static BOOL hasCode(NSError *e, SCStreamErrorCode code) { return e.code == code && [e.domain isEqualToString:SCStreamErrorDomain]; }

// displayLost recognizes the code that macOS reports when the captured display
// has been disconnected.
static BOOL displayLost(NSError *e) { return hasCode(e, SCStreamErrorNoCaptureSource); }

// shareableContent returns nil on failure, with err set unless macOS only has no
// display to list.
static SCShareableContent *shareableContent(int64_t limitNs, char *err) {
    __block SCShareableContent *content = nil;
    __block NSError *error = nil;
    dispatch_semaphore_t done = dispatch_semaphore_create(0);
    [SCShareableContent getShareableContentWithCompletionHandler:^(SCShareableContent *c, NSError *e) {
      content = c;
      error = e;
      dispatch_semaphore_signal(done);
    }];
    if (dispatch_semaphore_wait(done, dispatch_time(DISPATCH_TIME_NOW, limitNs)) != 0) {
        setError(err, @"listing displays timed out");
        return nil;
    }
    if (displayLost(error) || hasCode(error, SCStreamErrorNoDisplayList)) {
        return nil;
    }
    if (error || !content) {
        setError(err, [NSString stringWithFormat:@"list displays: %@", error ? error.localizedDescription : @"no content"]);
        return nil;
    }
    return content;
}

int faCheckAccess(void) {
    CGMainDisplayID();  // initializes the window server connection
    if (CGPreflightScreenCaptureAccess()) {
        return 1;
    }
    CGRequestScreenCaptureAccess();
    return 0;
}

// faScreenLocked reads two undocumented keys. The session key is absent while the
// screen is unlocked, so its absence proves nothing. The registry key must say
// unlocked explicitly. A missing session or an unexpected value counts as locked.
// macOS may derive the second key from the first, so check both after an update.
int faScreenLocked(void) {
    @autoreleasepool {
        NSDictionary *session = CFBridgingRelease(CGSessionCopyCurrentDictionary());
        if (![session[(__bridge NSString *)kCGSessionOnConsoleKey] isEqual:@YES]) {
            return 1;
        }
        id locked = session[@"CGSSessionScreenIsLocked"];
        if (locked && ![locked isEqual:@NO]) {
            return 1;
        }
        io_registry_entry_t root = IORegistryGetRootEntry(kIOMainPortDefault);
        id console = CFBridgingRelease(IORegistryEntryCreateCFProperty(root, CFSTR("IOConsoleLocked"), NULL, 0));
        IOObjectRelease(root);
        return ![console isEqual:@NO];
    }
}

// pixelSize reads a display's size in physical pixels. A running process can get
// no mode for a display that macOS added after it started, such as the stand-in
// when the monitor is switched away. ScreenCaptureKit still knows its size.
static BOOL pixelSize(SCDisplay *d, int32_t *width, int32_t *height) {
    CGDisplayModeRef mode = CGDisplayCopyDisplayMode(d.displayID);
    if (mode) {
        *width = (int32_t)CGDisplayModeGetPixelWidth(mode);
        *height = (int32_t)CGDisplayModeGetPixelHeight(mode);
        CGDisplayModeRelease(mode);
        return YES;
    }
    if (@available(macOS 14.0, *)) {
        SCContentFilter *filter = [[SCContentFilter alloc] initWithDisplay:d excludingWindows:@[]];
        *width = (int32_t)lround(filter.contentRect.size.width * filter.pointPixelScale);
        *height = (int32_t)lround(filter.contentRect.size.height * filter.pointPixelScale);
        return *width > 0 && *height > 0;
    }
    return NO;
}

int faDisplays(int64_t limitNs, FADisplay *out, int max, void **contentOut, char *err) {
    @autoreleasepool {
        SCShareableContent *content = shareableContent(limitNs, err);
        if (!content) {
            return err[0] ? -1 : 0;
        }
        if (contentOut) {
            *contentOut = (__bridge_retained void *)content;
        }
        int n = 0;
        for (int pass = 0; pass < 2; pass++) {  // main display first
            for (SCDisplay *d in content.displays) {
                BOOL isMain = CGPointEqualToPoint(d.frame.origin, CGPointZero);  // by definition
                if ((pass == 0) != isMain || n == max) {
                    continue;
                }
                int32_t width, height;
                if (pixelSize(d, &width, &height)) {
                    out[n++] = (FADisplay){d.displayID, width, height, isMain};
                }
            }
        }
        return n;
    }
}

void faReleaseContent(void *content) { CFRelease(content); }

@interface FACapture : NSObject <SCStreamOutput, SCStreamDelegate> {
  @public
    uintptr_t handle;
    dispatch_queue_t queue;
    VTCompressionSessionRef session;
    SCStream *stream;
    atomic_bool stopping;
    NSMutableData *scratch;  // reused for non-contiguous samples; guarded by @synchronized(self)
    // Owned by queue.
    CVPixelBufferRef latest;
    int64_t latestPTS;
    int64_t lastSubmitted;
    BOOL submitted;
    BOOL started;
    BOOL stopped;
}
- (void)apply:(int)action;
@end

@implementation FACapture

// apply submits the latest capture when the pacer allows it. A capture that
// was already submitted is re-encoded with the current host time.
- (void)apply:(int)action {
    if (stopped || !latest || action == FAActionNone) {
        return;
    }
    int64_t pts = latestPTS;
    if (submitted && pts <= lastSubmitted) {
        pts = micros(CMClockGetTime(CMClockGetHostTimeClock()));
        if (pts <= lastSubmitted) {
            pts = lastSubmitted + 1;
        }
    }
    lastSubmitted = pts;
    submitted = YES;
    NSDictionary *props = nil;
    if (action == FAActionSubmitIDR) {
        props = @{(__bridge NSString *)kVTEncodeFrameOptionKey_ForceKeyFrame : @YES};
    }
    OSStatus s = VTCompressionSessionEncodeFrame(session, latest, CMTimeMake(pts, 1000000), kCMTimeInvalid,
                                                 (__bridge CFDictionaryRef)props, (void *)(uintptr_t)nowNs(), NULL);
    if (s != noErr) {
        stopped = YES;
        NSString *message = [NSString stringWithFormat:@"the encoder rejected a frame (VideoToolbox status %d)", (int)s];
        faGoStopped(handle, (char *)message.UTF8String, 0);
    }
}

- (void)stream:(SCStream *)s didOutputSampleBuffer:(CMSampleBufferRef)sb ofType:(SCStreamOutputType)type {
    (void)s;
    if (type != SCStreamOutputTypeScreen || stopped) {
        return;
    }
    CFArrayRef attachments = CMSampleBufferGetSampleAttachmentsArray(sb, false);
    if (!attachments || CFArrayGetCount(attachments) == 0) {
        return;
    }
    NSDictionary *info = (__bridge NSDictionary *)CFArrayGetValueAtIndex(attachments, 0);
    if ([info[SCStreamFrameInfoStatus] integerValue] != SCFrameStatusComplete) {
        return;
    }
    CVPixelBufferRef pb = CMSampleBufferGetImageBuffer(sb);
    if (!pb) {
        return;
    }
    // ScreenCaptureKit writes BT.601 YCbCr here even when asked for BT.709, and
    // does not tag it. Describe the pixels so VideoToolbox converts them to the
    // BT.709 matrix the stream declares. The colour space tag would hide the matrix.
    CVBufferRemoveAttachment(pb, kCVImageBufferCGColorSpaceKey);
    CVBufferRemoveAttachment(pb, kCVImageBufferICCProfileKey);
    CVBufferSetAttachment(pb, kCVImageBufferColorPrimariesKey, kCVImageBufferColorPrimaries_ITU_R_709_2, kCVAttachmentMode_ShouldPropagate);
    CVBufferSetAttachment(pb, kCVImageBufferTransferFunctionKey, kCVImageBufferTransferFunction_sRGB, kCVAttachmentMode_ShouldPropagate);
    CVBufferSetAttachment(pb, kCVImageBufferYCbCrMatrixKey, kCVImageBufferYCbCrMatrix_ITU_R_601_4, kCVAttachmentMode_ShouldPropagate);
    CVPixelBufferRetain(pb);
    if (latest) {
        CVPixelBufferRelease(latest);
    }
    latest = pb;
    latestPTS = micros(CMSampleBufferGetPresentationTimeStamp(sb));
    [self apply:faGoPace(handle, FAEventCaptured)];
}

- (void)stream:(SCStream *)s didStopWithError:(NSError *)error {
    (void)s;
    if (atomic_load(&stopping)) {
        return;
    }
    // Stopping it again would only fail and could delay faStop.
    dispatch_async(queue, ^{
      self->started = NO;
    });
    NSString *message = [NSString stringWithFormat:@"capture stopped: %@ (code %ld)", error.localizedDescription, (long)error.code];
    faGoStopped(handle, (char *)message.UTF8String, displayLost(error));
}
@end

// deliver passes one encoded sample to Go while the sample buffer is valid.
static void deliver(FACapture *c, CMSampleBufferRef sb, int64_t encodeMicros) {
    BOOL key = YES;
    CFArrayRef attachments = CMSampleBufferGetSampleAttachmentsArray(sb, false);
    if (attachments && CFArrayGetCount(attachments) > 0) {
        CFBooleanRef notSync = CFDictionaryGetValue(CFArrayGetValueAtIndex(attachments, 0), kCMSampleAttachmentKey_NotSync);
        key = !(notSync && CFBooleanGetValue(notSync));
    }
    CMFormatDescriptionRef format = CMSampleBufferGetFormatDescription(sb);
    size_t count = 0;
    int nalLen = 0;
    OSStatus s = CMVideoFormatDescriptionGetHEVCParameterSetAtIndex(format, 0, NULL, NULL, &count, &nalLen);
    uint8_t *params[FAMaxParams] = {0};
    size_t sizes[FAMaxParams] = {0};
    int n = 0;
    if (s == noErr && key) {
        if (count > FAMaxParams) {
            s = kCMFormatDescriptionError_InvalidParameter;
        }
        for (size_t i = 0; s == noErr && i < count; i++) {
            const uint8_t *p = NULL;
            s = CMVideoFormatDescriptionGetHEVCParameterSetAtIndex(format, i, &p, &sizes[n], NULL, NULL);
            params[n++] = (uint8_t *)p;
        }
    }
    CMBlockBufferRef block = CMSampleBufferGetDataBuffer(sb);
    size_t total = block ? CMBlockBufferGetDataLength(block) : 0;
    if (s != noErr || !block) {
        faGoEncoded(c->handle, s != noErr ? (int)s : FAStatusNoData, NULL, 0, 0, NULL, NULL, 0, 0, key, encodeMicros);
        return;
    }
    if (CMBlockBufferIsRangeContiguous(block, 0, total)) {
        char *data = NULL;
        s = CMBlockBufferGetDataPointer(block, 0, NULL, NULL, &data);
        if (s != noErr || !data) {
            faGoEncoded(c->handle, s != noErr ? (int)s : FAStatusNoData, NULL, 0, 0, NULL, NULL, 0, 0, key, encodeMicros);
            return;
        }
        faGoEncoded(c->handle, 0, (uint8_t *)data, total, nalLen, params, sizes, n, micros(CMSampleBufferGetPresentationTimeStamp(sb)), key,
                    encodeMicros);
        return;
    }
    // Copy a non-contiguous sample into the reusable scratch buffer, checking
    // the picture limit before allocating.
    if (total > FAMaxPictureBytes) {
        faGoEncoded(c->handle, FAStatusTooLarge, NULL, 0, 0, NULL, NULL, 0, 0, key, encodeMicros);
        return;
    }
    @synchronized(c) {
        if (!c->scratch) {
            c->scratch = [NSMutableData data];
        }
        c->scratch.length = total;
        s = CMBlockBufferCopyDataBytes(block, 0, total, c->scratch.mutableBytes);
        if (s != noErr) {
            faGoEncoded(c->handle, (int)s, NULL, 0, 0, NULL, NULL, 0, 0, key, encodeMicros);
            return;
        }
        faGoEncoded(c->handle, 0, (uint8_t *)c->scratch.mutableBytes, total, nalLen, params, sizes, n,
                    micros(CMSampleBufferGetPresentationTimeStamp(sb)), key, encodeMicros);
    }
}

static void onEncoded(void *refcon, void *frameRefcon, OSStatus status, VTEncodeInfoFlags flags, CMSampleBufferRef sb) {
    FACapture *c = (__bridge FACapture *)refcon;
    int64_t encodeMicros = (int64_t)(nowNs() - (uint64_t)(uintptr_t)frameRefcon) / 1000;
    if (status != noErr) {
        faGoEncoded(c->handle, (int)status, NULL, 0, 0, NULL, NULL, 0, 0, 0, encodeMicros);
    } else if (!sb || (flags & kVTEncodeInfo_FrameDropped)) {
        faGoEncoded(c->handle, FAStatusDropped, NULL, 0, 0, NULL, NULL, 0, 0, 0, encodeMicros);
    } else {
        deliver(c, sb, encodeMicros);
    }
    dispatch_async(c->queue, ^{
      if (!c->stopped) {
          [c apply:faGoPace(c->handle, FAEventEncoded)];
      }
    });
}

static NSString *startEncoder(FACapture *c, int32_t width, int32_t height, int32_t fps, int32_t bitrateMbps) {
    NSDictionary *spec = @{
        (__bridge NSString *)kVTVideoEncoderSpecification_RequireHardwareAcceleratedVideoEncoder : @YES,
        (__bridge NSString *)kVTVideoEncoderSpecification_EnableLowLatencyRateControl : @YES,
    };
    OSStatus s = VTCompressionSessionCreate(NULL, width, height, kCMVideoCodecType_HEVC, (__bridge CFDictionaryRef)spec, NULL, NULL,
                                            onEncoded, (__bridge void *)c, &c->session);
    if (s != noErr) {
        c->session = NULL;
        return [NSString stringWithFormat:@"no hardware HEVC encoder is available (VideoToolbox status %d)", (int)s];
    }
    // The transfer function matches the capture colour space. With BT.709 for both,
    // dark tones came out too light on the viewer.
    NSArray *props = @[
        @[ (__bridge NSString *)kVTCompressionPropertyKey_RealTime, @YES ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_AllowFrameReordering, @NO ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_ProfileLevel, (__bridge NSString *)kVTProfileLevel_HEVC_Main10_AutoLevel ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_ExpectedFrameRate, @(fps) ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_AverageBitRate, @(bitrateMbps * 1000000) ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_MaxKeyFrameInterval, @(fps * 5) ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_MaxKeyFrameIntervalDuration, @5 ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_ColorPrimaries, (__bridge NSString *)kCVImageBufferColorPrimaries_ITU_R_709_2 ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_TransferFunction, (__bridge NSString *)kCVImageBufferTransferFunction_sRGB ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_YCbCrMatrix, (__bridge NSString *)kCVImageBufferYCbCrMatrix_ITU_R_709_2 ],
    ];
    for (NSArray *kv in props) {
        s = VTSessionSetProperty(c->session, (__bridge CFStringRef)kv[0], (__bridge CFTypeRef)kv[1]);
        if (s != noErr) {
            return [NSString stringWithFormat:@"the encoder rejected %@ (VideoToolbox status %d)", kv[0], (int)s];
        }
    }
    if (@available(macOS 13.0, *)) {
        s = VTSessionSetProperty(c->session, kVTCompressionPropertyKey_ReferenceBufferCount, (__bridge CFNumberRef)@1);
        if (s != noErr)
            return [NSString stringWithFormat:@"ReferenceBufferCount rejected (VideoToolbox status %d)", (int)s];
    } else {
        return @"FreeAir hardware encoding requires macOS 13 or later";
    }
    s = VTCompressionSessionPrepareToEncodeFrames(c->session);
    if (s != noErr) {
        return [NSString stringWithFormat:@"prepare the encoder (VideoToolbox status %d)", (int)s];
    }
    return nil;
}

static NSString *startStream(FACapture *c, SCDisplay *display, int32_t width, int32_t height, int32_t scale, int32_t fps) {
    SCContentFilter *filter = [[SCContentFilter alloc] initWithDisplay:display excludingWindows:@[]];
    SCStreamConfiguration *config = [SCStreamConfiguration new];
    config.width = (size_t)width;
    config.height = (size_t)height;
    config.scalesToFit = scale != 0;
    config.minimumFrameInterval = CMTimeMake(3, 4 * fps);  // three quarters of the frame period
    config.queueDepth = 4;
    config.showsCursor = YES;
    config.pixelFormat = kCVPixelFormatType_420YpCbCr10BiPlanarVideoRange;
    config.colorMatrix = kCVImageBufferYCbCrMatrix_ITU_R_601_4;  // what it produces; see the tags above
    config.colorSpaceName = kCGColorSpaceSRGB;
    c->stream = [[SCStream alloc] initWithFilter:filter configuration:config delegate:c];
    NSError *error = nil;
    if (![c->stream addStreamOutput:c type:SCStreamOutputTypeScreen sampleHandlerQueue:c->queue error:&error]) {
        return [NSString stringWithFormat:@"add the capture output: %@", error.localizedDescription];
    }
    // Serialize startup completion with shutdown. A late success must stop
    // the stream without accessing the encoder or calling back into Go.
    __weak SCStream *requested = c->stream;
    [c->stream startCaptureWithCompletionHandler:^(NSError *error) {
      SCStream *stream = requested;
      dispatch_async(c->queue, ^{
        if (c->stopped) {
            if (!error) {
                [stream stopCaptureWithCompletionHandler:nil];
            }
        } else if (error) {
            c->stopped = YES;
            NSString *message = [NSString stringWithFormat:@"start capture: %@ (code %ld)", error.localizedDescription, (long)error.code];
            faGoStopped(c->handle, (char *)message.UTF8String, displayLost(error));
        } else {
            c->started = YES;
        }
      });
    }];
    return nil;
}

void *faStart(uintptr_t handle, void *contentRef, uint32_t displayID, int32_t width, int32_t height, int32_t scale, int32_t fps,
              int32_t bitrateMbps, char *err) {
    @autoreleasepool {
        SCShareableContent *content = (__bridge SCShareableContent *)contentRef;
        SCDisplay *display = nil;
        for (SCDisplay *d in content.displays) {
            if (d.displayID == displayID) {
                display = d;
            }
        }
        if (!display) {
            setError(err, @"the display is no longer available");
            return NULL;
        }
        FACapture *c = [FACapture new];
        c->handle = handle;
        c->queue = dispatch_queue_create("freeair.capture",
                                         dispatch_queue_attr_make_with_qos_class(DISPATCH_QUEUE_SERIAL, QOS_CLASS_USER_INTERACTIVE, 0));
        NSString *problem = startEncoder(c, width, height, fps, bitrateMbps);
        if (!problem) {
            problem = startStream(c, display, width, height, scale, fps);
        }
        if (problem) {
            atomic_store(&c->stopping, true);
            if (c->session) {
                VTCompressionSessionInvalidate(c->session);
                CFRelease(c->session);
                c->session = NULL;
            }
            c->stream = nil;
            setError(err, problem);
            return NULL;
        }
        return (__bridge_retained void *)c;
    }
}

void faRefresh(void *capture) {
    FACapture *c = (__bridge FACapture *)capture;
    dispatch_async(c->queue, ^{
      if (!c->stopped) {
          [c apply:faGoPace(c->handle, FAEventRefresh)];
      }
    });
}

void faStop(void *capture) {
    @autoreleasepool {
        FACapture *c = (__bridge_transfer FACapture *)capture;
        atomic_store(&c->stopping, true);
        __block BOOL started;
        dispatch_sync(c->queue, ^{
          c->stopped = YES;
          started = c->started;
        });
        if (started) {
            dispatch_semaphore_t done = dispatch_semaphore_create(0);
            [c->stream stopCaptureWithCompletionHandler:^(NSError *e) {
              (void)e;
              dispatch_semaphore_signal(done);
            }];
            dispatch_semaphore_wait(done, dispatch_time(DISPATCH_TIME_NOW, 5 * NSEC_PER_SEC));
        }
        VTCompressionSessionCompleteFrames(c->session, kCMTimeInvalid);
        VTCompressionSessionInvalidate(c->session);
        CFRelease(c->session);
        c->session = NULL;
        dispatch_sync(c->queue, ^{
          if (c->latest) {
              CVPixelBufferRelease(c->latest);
              c->latest = NULL;
          }
        });
        c->stream = nil;
    }
}
