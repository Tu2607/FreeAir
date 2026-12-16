// Milestone 2 hardware probe for spec 003 (docs/specs/003-macos-capture-encode.md).
// It answers the open ScreenCaptureKit and VideoToolbox questions on real hardware.
// It needs Screen Recording permission for the terminal that runs it.
//
// Build from the repository root:
//   mkdir -p build && clang -fobjc-arc -O2 -Wall -Wextra \
//     -framework Foundation -framework CoreGraphics -framework CoreMedia -framework CoreVideo \
//     -framework ScreenCaptureKit -framework VideoToolbox \
//     tools/capture-probe/probe.m -o build/capture-probe
// Run it from an empty directory and keep the log:
//   ./build/capture-probe | tee probe.log
// Capture pacing only (no recordings): ./build/capture-probe fps | tee fps.log
// Encoder latency and colour transfer (no recordings): ./build/capture-probe latency | tee latency.log
// Colour check, one still frame encoded with and without its CGColorSpace: ./build/capture-probe colour
// For motion, open tools/capture-probe/motion.html in Safari in a large visible
// window. Click it to pause before the idle test and keep the pointer still.
//
// The probe writes probe-<case>.h265 recordings to the current directory and
// refuses to overwrite existing files. Recordings contain your screen.
#import <Foundation/Foundation.h>
#import <CoreGraphics/CoreGraphics.h>
#import <CoreMedia/CoreMedia.h>
#import <CoreVideo/CoreVideo.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#import <VideoToolbox/VideoToolbox.h>
#include <fcntl.h>
#include <math.h>
#include <stdatomic.h>
#include <stdio.h>
#include <time.h>
#include <unistd.h>

static const int kFPS = 60;
static const int kBitrateMbps = 100;
static const uint8_t kStartCode[4] = {0, 0, 0, 1};

static uint64_t nowNs(void) { return clock_gettime_nsec_np(CLOCK_UPTIME_RAW); }
static double nowMs(void) { return (double)nowNs() / 1e6; }

static void waitEnter(const char *msg) {
    printf("\n>>> %s\n", msg);
    fflush(stdout);
    int c;
    while ((c = getchar()) != '\n' && c != EOF) {
    }
}

// Enc owns one compression session and its statistics.
@interface Enc : NSObject {
  @public
    VTCompressionSessionRef vt;
    FILE *out;
    NSObject *submitLock;
    atomic_bool forceKey;
    double t0;
    double lastSubmitPTS;
    int frames, keyframes, errors, dropped, maxTid, noncontiguous, malformed;
    long long bytes, maxBytes, maxKeyBytes;
    double encSum, encMax;
    NSMutableArray<NSString *> *keyLog;
    NSMutableSet<NSNumber *> *syncTypes;
    NSMutableSet<NSNumber *> *nalLengths;
    dispatch_semaphore_t refreshDone;
    double refreshLatency;
    int refreshType;
    BOOL refreshKey;
}
@end
@implementation Enc
@end

static void writeOut(Enc *e, const void *p, size_t n) {
    if (e->out) {
        fwrite(p, 1, n, e->out);
    }
}

// onEncoded converts each sample to Annex-B as the production bridge will.
// The frame refcon carries the submit time in nanoseconds; bit 0 marks a refresh.
static void onEncoded(void *refcon, void *frameRefcon, OSStatus status, VTEncodeInfoFlags flags, CMSampleBufferRef sb) {
    Enc *e = (__bridge Enc *)refcon;
    uint64_t tag = (uint64_t)(uintptr_t)frameRefcon;
    BOOL refresh = (tag & 1) != 0;
    double latency = (double)(nowNs() - (tag & ~1ULL)) / 1e6;
    @synchronized(e) {
        if (flags & kVTEncodeInfo_FrameDropped) {
            e->dropped++;
        }
        if (status != noErr || sb == NULL) {
            if (status != noErr) {
                e->errors++;
                printf("RESULT encode.error status=%d refresh=%d\n", (int)status, refresh);
            }
            if (refresh) {
                e->refreshLatency = -1;
                dispatch_semaphore_signal(e->refreshDone);
            }
            return;
        }
        BOOL key = YES;
        CFArrayRef atts = CMSampleBufferGetSampleAttachmentsArray(sb, false);
        if (atts && CFArrayGetCount(atts) > 0) {
            CFDictionaryRef d = CFArrayGetValueAtIndex(atts, 0);
            CFBooleanRef notSync = CFDictionaryGetValue(d, kCMSampleAttachmentKey_NotSync);
            key = !(notSync && CFBooleanGetValue(notSync));
        }
        CMFormatDescriptionRef fmt = CMSampleBufferGetFormatDescription(sb);
        size_t psCount = 0;
        int nalLen = 0;
        CMVideoFormatDescriptionGetHEVCParameterSetAtIndex(fmt, 0, NULL, NULL, &psCount, &nalLen);
        [e->nalLengths addObject:@(nalLen)];
        CMBlockBufferRef bb = CMSampleBufferGetDataBuffer(sb);
        size_t total = CMBlockBufferGetDataLength(bb);
        NSMutableData *scratch = nil;
        char *data = NULL;
        if (CMBlockBufferIsRangeContiguous(bb, 0, total)) {
            CMBlockBufferGetDataPointer(bb, 0, NULL, NULL, &data);
        } else {
            e->noncontiguous++;
            scratch = [NSMutableData dataWithLength:total];
            CMBlockBufferCopyDataBytes(bb, 0, total, scratch.mutableBytes);
            data = scratch.mutableBytes;
        }
        size_t size = 0;
        if (key) {
            for (size_t i = 0; i < psCount; i++) {
                const uint8_t *ps = NULL;
                size_t psLen = 0;
                if (CMVideoFormatDescriptionGetHEVCParameterSetAtIndex(fmt, i, &ps, &psLen, NULL, NULL) == noErr) {
                    writeOut(e, kStartCode, 4);
                    writeOut(e, ps, psLen);
                    size += 4 + psLen;
                }
            }
        }
        int firstVCL = -1;
        const uint8_t *p = (const uint8_t *)data;
        size_t off = 0;
        while (off < total) {
            if (nalLen < 1 || nalLen > 4 || off + (size_t)nalLen > total) {
                e->malformed++;
                break;
            }
            size_t n = 0;
            for (int i = 0; i < nalLen; i++) {
                n = n << 8 | p[off + i];
            }
            off += (size_t)nalLen;
            if (n < 2 || off + n > total) {
                e->malformed++;
                break;
            }
            int type = (p[off] >> 1) & 0x3f;
            int tid = (p[off + 1] & 7) - 1;
            if (tid > e->maxTid) {
                e->maxTid = tid;
            }
            if (type < 32 && firstVCL < 0) {
                firstVCL = type;
            }
            writeOut(e, kStartCode, 4);
            writeOut(e, p + off, n);
            size += 4 + n;
            off += n;
        }
        e->frames++;
        e->bytes += (long long)size;
        if ((long long)size > e->maxBytes) {
            e->maxBytes = (long long)size;
        }
        e->encSum += latency;
        if (latency > e->encMax) {
            e->encMax = latency;
        }
        if (key) {
            e->keyframes++;
            if ((long long)size > e->maxKeyBytes) {
                e->maxKeyBytes = (long long)size;
            }
            [e->syncTypes addObject:@(firstVCL)];
            [e->keyLog addObject:[NSString stringWithFormat:@"t=%.0fms type=%d bytes=%zu%s", nowMs() - e->t0, firstVCL, size,
                                                            refresh ? " refresh" : ""]];
        }
        if (refresh) {
            e->refreshLatency = latency;
            e->refreshType = firstVCL;
            e->refreshKey = key;
            dispatch_semaphore_signal(e->refreshDone);
        }
    }
}

static void encodeFrame(Enc *e, CVPixelBufferRef pb, CMTime pts, BOOL refresh) {
    NSDictionary *props = nil;
    if (refresh || atomic_exchange(&e->forceKey, false)) {
        props = @{(__bridge NSString *)kVTEncodeFrameOptionKey_ForceKeyFrame : @YES};
    }
    uint64_t tag = (nowNs() & ~1ULL) | (refresh ? 1 : 0);
    @synchronized(e->submitLock) {
        e->lastSubmitPTS = CMTimeGetSeconds(pts);
        OSStatus s = VTCompressionSessionEncodeFrame(e->vt, pb, pts, kCMTimeInvalid, (__bridge CFDictionaryRef)props,
                                                     (void *)(uintptr_t)tag, NULL);
        if (s != noErr) {
            printf("RESULT submit.error status=%d refresh=%d\n", (int)s, refresh);
        }
    }
}

// Probe receives ScreenCaptureKit samples and holds the latest complete buffer.
@interface Probe : NSObject <SCStreamOutput, SCStreamDelegate> {
  @public
    Enc *enc;
    CVPixelBufferRef held;
    double lastComplete;
    int status[8];
    int complete;
    double maxGapMs;
    int gapHist[5];
    size_t bufW, bufH;
    OSType bufFormat;
}
@end

@implementation Probe
- (void)stream:(SCStream *)stream didOutputSampleBuffer:(CMSampleBufferRef)sb ofType:(SCStreamOutputType)type {
    if (type != SCStreamOutputTypeScreen) {
        return;
    }
    CFArrayRef atts = CMSampleBufferGetSampleAttachmentsArray(sb, false);
    if (!atts || CFArrayGetCount(atts) == 0) {
        return;
    }
    NSDictionary *d = (__bridge NSDictionary *)CFArrayGetValueAtIndex(atts, 0);
    NSInteger st = [d[SCStreamFrameInfoStatus] integerValue];
    CVPixelBufferRef pb = NULL;
    Enc *e = nil;
    @synchronized(self) {
        if (st >= 0 && st < 8) {
            status[st]++;
        }
        if (st != SCFrameStatusComplete) {
            return;
        }
        pb = CMSampleBufferGetImageBuffer(sb);
        if (!pb) {
            return;
        }
        complete++;
        double now = nowMs();
        if (lastComplete > 0) {
            double gap = now - lastComplete;
            if (gap > maxGapMs) {
                maxGapMs = gap;
            }
            gapHist[gap < 15 ? 0 : gap < 18 ? 1 : gap < 25 ? 2 : gap < 40 ? 3 : 4]++;
        }
        bufW = CVPixelBufferGetWidth(pb);
        bufH = CVPixelBufferGetHeight(pb);
        bufFormat = CVPixelBufferGetPixelFormatType(pb);
        lastComplete = now;
        CVPixelBufferRetain(pb);
        if (held) {
            CVPixelBufferRelease(held);
        }
        held = pb;
        e = enc;
    }
    if (e) {
        encodeFrame(e, pb, CMSampleBufferGetPresentationTimeStamp(sb), NO);
    }
}

- (void)stream:(SCStream *)stream didStopWithError:(NSError *)error {
    printf("RESULT capture.stopped error=\"%s\"\n", error.localizedDescription.UTF8String);
}
@end

static VTCompressionSessionRef makeSession(Enc *e, const char *label, int32_t w, int32_t h, BOOL lowLatency) {
    NSMutableDictionary *spec = [@{
        (__bridge NSString *)kVTVideoEncoderSpecification_RequireHardwareAcceleratedVideoEncoder : @YES
    } mutableCopy];
    if (lowLatency) {
        spec[(__bridge NSString *)kVTVideoEncoderSpecification_EnableLowLatencyRateControl] = @YES;
    }
    VTCompressionSessionRef vt = NULL;
    OSStatus s = VTCompressionSessionCreate(NULL, w, h, kCMVideoCodecType_HEVC, (__bridge CFDictionaryRef)spec, NULL, NULL,
                                            onEncoded, (__bridge void *)e, &vt);
    printf("RESULT %s.session.create=%d\n", label, (int)s);
    if (s != noErr) {
        return NULL;
    }
    double bytesPerSecond = kBitrateMbps * 1e6 / 8;
    NSArray *props = @[
        @[ (__bridge NSString *)kVTCompressionPropertyKey_RealTime, @YES ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_AllowFrameReordering, @NO ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_AllowOpenGOP, @NO ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_ProfileLevel, (__bridge NSString *)kVTProfileLevel_HEVC_Main10_AutoLevel ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_ExpectedFrameRate, @(kFPS) ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_AverageBitRate, @(kBitrateMbps * 1000000) ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_DataRateLimits, @[ @(bytesPerSecond * 1.5), @1.0 ] ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_MaxKeyFrameInterval, @(kFPS * 2) ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_MaxKeyFrameIntervalDuration, @2.0 ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_ColorPrimaries, (__bridge NSString *)kCVImageBufferColorPrimaries_ITU_R_709_2 ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_TransferFunction, (__bridge NSString *)kCVImageBufferTransferFunction_ITU_R_709_2 ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_YCbCrMatrix, (__bridge NSString *)kCVImageBufferYCbCrMatrix_ITU_R_709_2 ],
    ];
    for (NSArray *kv in props) {
        s = VTSessionSetProperty(vt, (__bridge CFStringRef)kv[0], (__bridge CFTypeRef)kv[1]);
        printf("RESULT %s.set.%s=%d\n", label, [kv[0] UTF8String], (int)s);
    }
    s = VTCompressionSessionPrepareToEncodeFrames(vt);
    printf("RESULT %s.prepare=%d\n", label, (int)s);
    NSArray *readBack = @[
        (__bridge NSString *)kVTCompressionPropertyKey_UsingHardwareAcceleratedVideoEncoder,
        (__bridge NSString *)kVTCompressionPropertyKey_DataRateLimits,
        (__bridge NSString *)kVTCompressionPropertyKey_MaxKeyFrameInterval,
        (__bridge NSString *)kVTCompressionPropertyKey_ProfileLevel,
        (__bridge NSString *)kVTCompressionPropertyKey_AverageBitRate,
    ];
    for (NSString *key in readBack) {
        CFTypeRef value = NULL;
        s = VTSessionCopyProperty(vt, (__bridge CFStringRef)key, NULL, &value);
        NSString *text = value ? [[(__bridge id)value description] stringByReplacingOccurrencesOfString:@"\n" withString:@" "] : @"(none)";
        printf("RESULT %s.get.%s=%d %s\n", label, key.UTF8String, (int)s, text.UTF8String);
        if (value) {
            CFRelease(value);
        }
    }
    return vt;
}

static SCStream *startStream(SCDisplay *d, Probe *p, size_t w, size_t h, BOOL scale, CMTime interval) {
    SCContentFilter *filter = [[SCContentFilter alloc] initWithDisplay:d excludingWindows:@[]];
    SCStreamConfiguration *c = [SCStreamConfiguration new];
    c.width = w;
    c.height = h;
    c.scalesToFit = scale;
    c.minimumFrameInterval = interval;
    c.queueDepth = 4;
    c.showsCursor = YES;
    c.pixelFormat = kCVPixelFormatType_420YpCbCr10BiPlanarVideoRange;
    c.colorMatrix = kCVImageBufferYCbCrMatrix_ITU_R_709_2;
    c.colorSpaceName = kCGColorSpaceITUR_709;
    SCStream *s = [[SCStream alloc] initWithFilter:filter configuration:c delegate:p];
    dispatch_queue_t q = dispatch_queue_create("freeair.capture",
                                               dispatch_queue_attr_make_with_qos_class(DISPATCH_QUEUE_SERIAL, QOS_CLASS_USER_INTERACTIVE, 0));
    NSError *err = nil;
    if (![s addStreamOutput:p type:SCStreamOutputTypeScreen sampleHandlerQueue:q error:&err]) {
        printf("RESULT capture.addOutput error=\"%s\"\n", err.localizedDescription.UTF8String);
        return nil;
    }
    __block NSError *startErr = nil;
    dispatch_semaphore_t sem = dispatch_semaphore_create(0);
    [s startCaptureWithCompletionHandler:^(NSError *e) {
      startErr = e;
      dispatch_semaphore_signal(sem);
    }];
    dispatch_semaphore_wait(sem, DISPATCH_TIME_FOREVER);
    if (startErr) {
        printf("RESULT capture.start error=\"%s\"\n", startErr.localizedDescription.UTF8String);
        return nil;
    }
    return s;
}

static void stopStream(SCStream *s) {
    dispatch_semaphore_t sem = dispatch_semaphore_create(0);
    [s stopCaptureWithCompletionHandler:^(NSError *e) {
      if (e) {
          printf("RESULT capture.stop error=\"%s\"\n", e.localizedDescription.UTF8String);
      }
      dispatch_semaphore_signal(sem);
    }];
    dispatch_semaphore_wait(sem, DISPATCH_TIME_FOREVER);
}

static void runCase(SCDisplay *d, const char *label, size_t w, size_t h, BOOL scale, BOOL lowLatency, double seconds, BOOL idleTest) {
    printf("\n== %s: %zux%zu scalesToFit=%d lowLatency=%d ==\n", label, w, h, scale, lowLatency);
    Enc *e = [Enc new];
    e->submitLock = [NSObject new];
    e->keyLog = [NSMutableArray array];
    e->syncTypes = [NSMutableSet set];
    e->nalLengths = [NSMutableSet set];
    e->refreshDone = dispatch_semaphore_create(0);
    e->maxTid = -1;
    e->vt = makeSession(e, label, (int32_t)w, (int32_t)h, lowLatency);
    if (!e->vt) {
        return;
    }
    char path[128];
    snprintf(path, sizeof path, "probe-%s.h265", label);
    int fd = open(path, O_WRONLY | O_CREAT | O_EXCL, 0600);
    if (fd < 0) {
        perror(path);
        VTCompressionSessionInvalidate(e->vt);
        CFRelease(e->vt);
        return;
    }
    e->out = fdopen(fd, "wb");
    Probe *p = [Probe new];
    waitEnter("Start continuous motion on the captured display (open tools/capture-probe/motion.html in a large Safari window), then press Enter here.");
    e->t0 = nowMs();
    p->enc = e;
    SCStream *s = startStream(d, p, w, h, scale, CMTimeMake(1, kFPS));
    if (s) {
        double start = nowMs();
        int previousComplete = 0;
        for (int sec = 1; sec <= (int)seconds; sec++) {
            usleep(1000000);
            if (sec == (int)seconds / 2) {
                atomic_store(&e->forceKey, true);
                printf("RESULT %s.forceKeyRequested t=%.0fms\n", label, nowMs() - e->t0);
            }
            int c;
            @synchronized(p) {
                c = p->complete;
            }
            printf("RESULT %s.second %d completeFrames=%d\n", label, sec, c - previousComplete);
            previousComplete = c;
        }
        double motionSec = (nowMs() - start) / 1000;
        int motionComplete;
        double maxGap;
        long long motionBytes;
        @synchronized(p) {
            motionComplete = p->complete;
            maxGap = p->maxGapMs;
        }
        @synchronized(e) {
            motionBytes = e->bytes;
        }
        printf("RESULT %s.motion seconds=%.2f captureFPS=%.1f maxGapMs=%.0f encodedMbps=%.1f\n", label, motionSec,
               motionComplete / motionSec, maxGap, (double)motionBytes * 8 / motionSec / 1e6);
        if (idleTest && motionComplete == 0) {
            printf("RESULT %s.idleTest skipped: no complete frames were captured\n", label);
        } else if (idleTest) {
            waitEnter("Stop all motion now (click the motion page to pause it, keep the pointer still and hide blinking cursors), "
                      "then press Enter here and leave the Mac untouched.");
            printf("Waiting for 2 s without screen updates (up to 60 s)...\n");
            fflush(stdout);
            int waitStart;
            @synchronized(p) {
                waitStart = p->complete;
            }
            double deadline = nowMs() + 60000;
            BOOL idle = NO;
            while (nowMs() < deadline) {
                double last;
                @synchronized(p) {
                    last = p->lastComplete;
                }
                if (nowMs() - last >= 2000) {
                    idle = YES;
                    break;
                }
                usleep(100000);
            }
            int waitFrames;
            @synchronized(p) {
                waitFrames = p->complete - waitStart;
            }
            printf("RESULT %s.idleReached=%d framesWhileWaiting=%d\n", label, idle, waitFrames);
            for (int i = 0; idle && i < 3; i++) {
                CVPixelBufferRef pb = NULL;
                @synchronized(p) {
                    pb = p->held ? CVPixelBufferRetain(p->held) : NULL;
                }
                if (!pb) {
                    printf("RESULT %s.refresh.%d noHeldBuffer\n", label, i);
                    break;
                }
                CMTime pts = CMClockGetTime(CMClockGetHostTimeClock());
                double previous = e->lastSubmitPTS;
                encodeFrame(e, pb, pts, YES);
                CVPixelBufferRelease(pb);
                long timedOut = dispatch_semaphore_wait(e->refreshDone, dispatch_time(DISPATCH_TIME_NOW, 500 * NSEC_PER_MSEC));
                @synchronized(e) {
                    printf("RESULT %s.refresh.%d timedOut=%ld latencyMs=%.2f key=%d firstVCLType=%d ptsAfterPrevious=%.6fs\n", label, i,
                           timedOut, e->refreshLatency, e->refreshKey, e->refreshType, CMTimeGetSeconds(pts) - previous);
                }
                usleep(500000);
            }
        }
        stopStream(s);
    }
    VTCompressionSessionCompleteFrames(e->vt, kCMTimeInvalid);
    @synchronized(p) {
        OSType f = p->bufFormat;
        printf("RESULT %s.capture buffer=%zux%zu format=%c%c%c%c complete=%d status[complete,idle,blank,suspended,started,stopped]=%d,%d,%d,%d,%d,%d\n",
               label, p->bufW, p->bufH, (char)(f >> 24), (char)(f >> 16), (char)(f >> 8), (char)f, p->complete, p->status[0], p->status[1],
               p->status[2], p->status[3], p->status[4], p->status[5]);
        if (p->held) {
            CVPixelBufferRelease(p->held);
            p->held = NULL;
        }
        p->enc = nil;
    }
    @synchronized(e) {
        printf("RESULT %s.encode frames=%d keyframes=%d syncVCLTypes=%s maxTemporalID=%d nalLengthSizes=%s avgMs=%.2f maxMs=%.2f maxBytes=%lld maxKeyBytes=%lld noncontiguous=%d malformed=%d errors=%d dropped=%d\n",
               label, e->frames, e->keyframes, [[e->syncTypes.allObjects componentsJoinedByString:@","] UTF8String], e->maxTid,
               [[e->nalLengths.allObjects componentsJoinedByString:@","] UTF8String], e->frames ? e->encSum / e->frames : 0, e->encMax,
               e->maxBytes, e->maxKeyBytes, e->noncontiguous, e->malformed, e->errors, e->dropped);
        for (NSString *k in e->keyLog) {
            printf("RESULT %s.keyframe %s\n", label, k.UTF8String);
        }
    }
    VTCompressionSessionInvalidate(e->vt);
    CFRelease(e->vt);
    fclose(e->out);
    printf("RESULT %s.file=%s\n", label, path);
}

// fpsCase measures capture pacing alone, without encoding or recording.
static void fpsCase(SCDisplay *d, size_t w, size_t h, CMTime interval, const char *label) {
    printf("\n== fps %s ==\n", label);
    Probe *p = [Probe new];
    SCStream *s = startStream(d, p, w, h, NO, interval);
    if (!s) {
        return;
    }
    int previous = 0;
    for (int sec = 1; sec <= 5; sec++) {
        usleep(1000000);
        int c;
        @synchronized(p) {
            c = p->complete;
        }
        printf("RESULT fps-%s.second %d completeFrames=%d\n", label, sec, c - previous);
        previous = c;
    }
    stopStream(s);
    @synchronized(p) {
        printf("RESULT fps-%s gapsMs[<15,15-18,18-25,25-40,>=40]=%d,%d,%d,%d,%d maxGapMs=%.1f\n", label, p->gapHist[0], p->gapHist[1],
               p->gapHist[2], p->gapHist[3], p->gapHist[4], p->maxGapMs);
        if (p->held) {
            CVPixelBufferRelease(p->held);
            p->held = NULL;
        }
    }
}

// ---- latency mode ----
// It looks for the per-frame colour transfer seen in the host profile and
// compares encoder settings. It encodes without recording anything.

typedef struct {
    const char *name;
    int colour;           // 0: BT.709 as in the host, 1: none, 2: copied from the capture buffer
    BOOL stripColorSpace; // remove the CGColorSpace and ICC attachments before encoding
    BOOL speed;           // PrioritizeEncodingSpeedOverQuality
    BOOL zeroDelay;       // MaxFrameDelayCount = 0
} Variant;

enum { kMaxSamples = 4096 };

@interface Lat : NSObject {
  @public
    VTCompressionSessionRef vt;
    BOOL strip;
    BOOL measuring;
    int n, errors, dropped;
    double ms[kMaxSamples];
}
@end
@implementation Lat
@end

@interface LatProbe : Probe {
  @public
    Lat *lat;
    CVPixelBufferRef first;
    BOOL measuring;
    int nd, frames;
    double delay[kMaxSamples];
}
@end

static void onLatEncoded(void *refcon, void *frameRefcon, OSStatus status, VTEncodeInfoFlags flags, CMSampleBufferRef sb) {
    Lat *l = (__bridge Lat *)refcon;
    double ms = (double)(nowNs() - (uint64_t)(uintptr_t)frameRefcon) / 1e6;
    @synchronized(l) {
        if (flags & kVTEncodeInfo_FrameDropped) {
            l->dropped++;
        }
        if (status != noErr) {
            l->errors++;
            return;
        }
        if (sb && l->measuring && l->n < kMaxSamples) {
            l->ms[l->n++] = ms;
        }
    }
}

@implementation LatProbe
- (void)stream:(SCStream *)stream didOutputSampleBuffer:(CMSampleBufferRef)sb ofType:(SCStreamOutputType)type {
    if (type != SCStreamOutputTypeScreen) {
        return;
    }
    CFArrayRef atts = CMSampleBufferGetSampleAttachmentsArray(sb, false);
    if (!atts || CFArrayGetCount(atts) == 0) {
        return;
    }
    NSDictionary *d = (__bridge NSDictionary *)CFArrayGetValueAtIndex(atts, 0);
    if ([d[SCStreamFrameInfoStatus] integerValue] != SCFrameStatusComplete) {
        return;
    }
    CVPixelBufferRef pb = CMSampleBufferGetImageBuffer(sb);
    if (!pb) {
        return;
    }
    // Capture delay: from the frame's display time to this callback, both host time.
    double now = CMTimeGetSeconds(CMClockGetTime(CMClockGetHostTimeClock()));
    NSNumber *displayTime = d[SCStreamFrameInfoDisplayTime];
    double shown = displayTime ? CMTimeGetSeconds(CMClockMakeHostTimeFromSystemUnits(displayTime.unsignedLongLongValue))
                               : CMTimeGetSeconds(CMSampleBufferGetPresentationTimeStamp(sb));
    @synchronized(self) {
        if (!first) {
            first = CVPixelBufferRetain(pb);
        }
        if (measuring) {
            frames++;
            if (nd < kMaxSamples) {
                delay[nd++] = (now - shown) * 1000;
            }
        }
        Lat *l = lat;
        if (!l) {
            return;
        }
        if (l->strip) {
            CVBufferRemoveAttachment(pb, kCVImageBufferCGColorSpaceKey);
            CVBufferRemoveAttachment(pb, kCVImageBufferICCProfileKey);
        }
        uint64_t tag = nowNs();
        OSStatus s = VTCompressionSessionEncodeFrame(l->vt, pb, CMSampleBufferGetPresentationTimeStamp(sb), kCMTimeInvalid, NULL,
                                                     (void *)(uintptr_t)tag, NULL);
        if (s != noErr) {
            @synchronized(l) {
                l->errors++;
            }
        }
    }
}
@end

// describe prints CF values compactly: data as its length, colour spaces by name.
static NSString *describe(id v) {
    if (!v) {
        return @"(none)";
    }
    CFTypeRef cf = (__bridge CFTypeRef)v;
    if (CFGetTypeID(cf) == CGColorSpaceGetTypeID()) {
        CFStringRef name = CGColorSpaceCopyName((CGColorSpaceRef)cf);
        NSString *s = [NSString stringWithFormat:@"CGColorSpace(%@)", name ? (__bridge NSString *)name : @"unnamed"];
        if (name) {
            CFRelease(name);
        }
        return s;
    }
    if ([v isKindOfClass:[NSData class]]) {
        return [NSString stringWithFormat:@"<%lu bytes>", (unsigned long)[(NSData *)v length]];
    }
    if ([v isKindOfClass:[NSDictionary class]]) {
        NSMutableArray *parts = [NSMutableArray array];
        NSArray *keys = [[(NSDictionary *)v allKeys] sortedArrayUsingSelector:@selector(compare:)];
        for (id k in keys) {
            [parts addObject:[NSString stringWithFormat:@"%@=%@", k, describe(((NSDictionary *)v)[k])]];
        }
        return [NSString stringWithFormat:@"{%@}", [parts componentsJoinedByString:@", "]];
    }
    if ([v isKindOfClass:[NSArray class]]) {
        NSMutableArray *parts = [NSMutableArray array];
        for (id x in (NSArray *)v) {
            [parts addObject:describe(x)];
        }
        return [NSString stringWithFormat:@"[%@]", [parts componentsJoinedByString:@", "]];
    }
    return [[v description] stringByReplacingOccurrencesOfString:@"\n" withString:@" "];
}

static void logBuffer(CVPixelBufferRef pb) {
    OSType f = CVPixelBufferGetPixelFormatType(pb);
    printf("RESULT buffer format=%c%c%c%c size=%zux%zu planes=%zu ioSurface=%d\n", (char)(f >> 24), (char)(f >> 16), (char)(f >> 8),
           (char)f, CVPixelBufferGetWidth(pb), CVPixelBufferGetHeight(pb), CVPixelBufferGetPlaneCount(pb),
           CVPixelBufferGetIOSurface(pb) != NULL);
    for (size_t i = 0; i < CVPixelBufferGetPlaneCount(pb); i++) {
        printf("RESULT buffer plane%zu %zux%zu bytesPerRow=%zu\n", i, CVPixelBufferGetWidthOfPlane(pb, i),
               CVPixelBufferGetHeightOfPlane(pb, i), CVPixelBufferGetBytesPerRowOfPlane(pb, i));
    }
    CFDictionaryRef prop = CVBufferCopyAttachments(pb, kCVAttachmentMode_ShouldPropagate);
    CFDictionaryRef noProp = CVBufferCopyAttachments(pb, kCVAttachmentMode_ShouldNotPropagate);
    printf("RESULT buffer attachments.propagate=%s\n", describe((__bridge id)prop).UTF8String);
    printf("RESULT buffer attachments.noPropagate=%s\n", describe((__bridge id)noProp).UTF8String);
    if (prop) {
        CFRelease(prop);
    }
    if (noProp) {
        CFRelease(noProp);
    }
}

static int cmpDouble(const void *a, const void *b) {
    double x = *(const double *)a, y = *(const double *)b;
    return x < y ? -1 : x > y;
}

static void summarise(const char *label, double *v, int n) {
    if (n == 0) {
        printf("%s n=0", label);
        return;
    }
    qsort(v, (size_t)n, sizeof v[0], cmpDouble);
    double sum = 0;
    for (int i = 0; i < n; i++) {
        sum += v[i];
    }
    printf("%s n=%d avg=%.2f p50=%.2f p95=%.2f max=%.2f", label, n, sum / n, v[n / 2], v[(n * 95) / 100], v[n - 1]);
}

// transferSnapshots samples this process for 2 s with /usr/bin/sample and returns
// the most snapshots seen in VTPixelTransferSessionTransferImage, or -1.
static int transferSnapshots(void) {
    NSString *path = [NSTemporaryDirectory() stringByAppendingPathComponent:[NSString stringWithFormat:@"freeair-probe-%d.sample.txt", getpid()]];
    [[NSFileManager defaultManager] removeItemAtPath:path error:nil];
    NSTask *t = [NSTask new];
    t.executableURL = [NSURL fileURLWithPath:@"/usr/bin/sample"];
    t.arguments = @[ [NSString stringWithFormat:@"%d", getpid()], @"2", @"-file", path ];
    t.standardOutput = [NSFileHandle fileHandleWithNullDevice];
    t.standardError = [NSFileHandle fileHandleWithNullDevice];
    NSError *err = nil;
    if (![t launchAndReturnError:&err]) {
        printf("RESULT sample.error=\"%s\"\n", err.localizedDescription.UTF8String);
        return -1;
    }
    [t waitUntilExit];
    NSString *text = [NSString stringWithContentsOfFile:path encoding:NSUTF8StringEncoding error:nil];
    [[NSFileManager defaultManager] removeItemAtPath:path error:nil];
    if (!text) {
        printf("RESULT sample.error=\"no output (exit %d)\"\n", t.terminationStatus);
        return -1;
    }
    int most = 0;
    for (NSString *line in [text componentsSeparatedByString:@"\n"]) {
        NSRange r = [line rangeOfString:@" VTPixelTransferSessionTransferImage "];
        if (r.location == NSNotFound) {
            continue;
        }
        NSScanner *sc = [NSScanner scannerWithString:[line substringToIndex:r.location]];
        sc.charactersToBeSkipped = [NSCharacterSet characterSetWithCharactersInString:@" +!:|"];
        int n = 0;
        if ([sc scanInt:&n] && n > most) {
            most = n;
        }
    }
    return most;
}

static VTCompressionSessionRef makeLatSession(void *refcon, VTCompressionOutputCallback cb, int32_t w, int32_t h, Variant v,
                                              CVPixelBufferRef ref) {
    NSDictionary *spec = @{
        (__bridge NSString *)kVTVideoEncoderSpecification_RequireHardwareAcceleratedVideoEncoder : @YES,
        (__bridge NSString *)kVTVideoEncoderSpecification_EnableLowLatencyRateControl : @YES,
    };
    VTCompressionSessionRef vt = NULL;
    OSStatus s = VTCompressionSessionCreate(NULL, w, h, kCMVideoCodecType_HEVC, (__bridge CFDictionaryRef)spec, NULL, NULL,
                                            cb, refcon, &vt);
    if (s != noErr) {
        printf("RESULT %s.session.create=%d\n", v.name, (int)s);
        return NULL;
    }
    NSMutableArray *props = [@[
        @[ (__bridge NSString *)kVTCompressionPropertyKey_RealTime, @YES ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_AllowFrameReordering, @NO ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_ProfileLevel, (__bridge NSString *)kVTProfileLevel_HEVC_Main10_AutoLevel ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_ExpectedFrameRate, @(kFPS) ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_AverageBitRate, @(kBitrateMbps * 1000000) ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_MaxKeyFrameInterval, @(kFPS * 5) ],
        @[ (__bridge NSString *)kVTCompressionPropertyKey_MaxKeyFrameIntervalDuration, @5 ],
    ] mutableCopy];
    if (v.colour == 0) {
        [props addObjectsFromArray:@[
            @[ (__bridge NSString *)kVTCompressionPropertyKey_ColorPrimaries, (__bridge NSString *)kCVImageBufferColorPrimaries_ITU_R_709_2 ],
            @[ (__bridge NSString *)kVTCompressionPropertyKey_TransferFunction, (__bridge NSString *)kCVImageBufferTransferFunction_ITU_R_709_2 ],
            @[ (__bridge NSString *)kVTCompressionPropertyKey_YCbCrMatrix, (__bridge NSString *)kCVImageBufferYCbCrMatrix_ITU_R_709_2 ],
        ]];
    } else if (v.colour == 2) {
        CFStringRef keys[3][2] = {
            {kCVImageBufferColorPrimariesKey, kVTCompressionPropertyKey_ColorPrimaries},
            {kCVImageBufferTransferFunctionKey, kVTCompressionPropertyKey_TransferFunction},
            {kCVImageBufferYCbCrMatrixKey, kVTCompressionPropertyKey_YCbCrMatrix},
        };
        for (int i = 0; i < 3; i++) {
            CFTypeRef value = CVBufferCopyAttachment(ref, keys[i][0], NULL);
            printf("RESULT %s.buffer.%s=%s\n", v.name, [(__bridge NSString *)keys[i][0] UTF8String], describe((__bridge id)value).UTF8String);
            if (value) {
                [props addObject:@[ (__bridge NSString *)keys[i][1], (__bridge id)value ]];
                CFRelease(value);
            }
        }
    }
    if (v.speed) {
        [props addObject:@[ (__bridge NSString *)kVTCompressionPropertyKey_PrioritizeEncodingSpeedOverQuality, @YES ]];
    }
    if (v.zeroDelay) {
        [props addObject:@[ (__bridge NSString *)kVTCompressionPropertyKey_MaxFrameDelayCount, @0 ]];
    }
    for (NSArray *kv in props) {
        s = VTSessionSetProperty(vt, (__bridge CFStringRef)kv[0], (__bridge CFTypeRef)kv[1]);
        if (s != noErr) {
            printf("RESULT %s.set.%s=%d\n", v.name, [kv[0] UTF8String], (int)s);
        }
    }
    s = VTCompressionSessionPrepareToEncodeFrames(vt);
    if (s != noErr) {
        printf("RESULT %s.prepare=%d\n", v.name, (int)s);
    }
    CFTypeRef shared = NULL;
    s = VTSessionCopyProperty(vt, kVTCompressionPropertyKey_PixelBufferPoolIsShared, NULL, &shared);
    printf("RESULT %s.poolIsShared=%d %s\n", v.name, (int)s, describe((__bridge id)shared).UTF8String);
    if (shared) {
        CFRelease(shared);
    }
    CVPixelBufferPoolRef pool = VTCompressionSessionGetPixelBufferPool(vt);
    CFDictionaryRef attrs = pool ? CVPixelBufferPoolGetPixelBufferAttributes(pool) : NULL;
    printf("RESULT %s.poolAttributes=%s\n", v.name, describe((__bridge id)attrs).UTF8String);
    if (attrs) {
        printf("RESULT %s.captureBufferCompatibleWithPool=%d\n", v.name, CVPixelBufferIsCompatibleWithAttributes(ref, attrs));
    }
    return vt;
}

static void latencyMode(SCDisplay *d, size_t w, size_t h) {
    waitEnter("Start continuous motion on the captured display (open tools/capture-probe/motion.html in a large Safari window), then "
              "press Enter here. The run takes about a minute and records nothing.");
    LatProbe *p = [LatProbe new];
    SCStream *s = startStream(d, p, w, h, NO, CMTimeMake(3, 4 * kFPS));
    if (!s) {
        return;
    }
    CVPixelBufferRef ref = NULL;
    for (int i = 0; i < 50 && !ref; i++) {
        usleep(100000);
        @synchronized(p) {
            ref = p->first ? CVPixelBufferRetain(p->first) : NULL;
        }
    }
    if (!ref) {
        printf("RESULT latency: no complete frame in 5 s; is the motion page running?\n");
        stopStream(s);
        return;
    }
    logBuffer(ref);
    Variant variants[] = {
        {"baseline", 0, NO, NO, NO},
        {"no-colour-properties", 1, NO, NO, NO},
        {"buffer-colour-properties", 2, NO, NO, NO},
        {"speed-over-quality", 0, NO, YES, NO},
        {"max-frame-delay-0", 0, NO, NO, YES},
        // Last: removing attachments may persist on recycled capture surfaces.
        {"strip-colourspace", 0, YES, NO, NO},
    };
    for (size_t i = 0; i < sizeof variants / sizeof variants[0]; i++) {
        Variant v = variants[i];
        printf("\n== %s ==\n", v.name);
        Lat *l = [Lat new];
        l->strip = v.stripColorSpace;
        l->vt = makeLatSession((__bridge void *)l, onLatEncoded, (int32_t)w, (int32_t)h, v, ref);
        if (!l->vt) {
            continue;
        }
        @synchronized(p) {
            p->lat = l;
        }
        usleep(1000000); // warm up
        @synchronized(p) {
            p->measuring = YES;
            p->nd = 0;
            p->frames = 0;
        }
        @synchronized(l) {
            l->measuring = YES;
        }
        usleep(6000000);
        @synchronized(l) {
            l->measuring = NO;
        }
        int frames;
        @synchronized(p) {
            p->measuring = NO;
            frames = p->frames;
        }
        int transfer = transferSnapshots(); // after measuring, so sampling does not skew the timings
        @synchronized(p) {
            p->lat = nil;
        }
        VTCompressionSessionCompleteFrames(l->vt, kCMTimeInvalid);
        VTCompressionSessionInvalidate(l->vt);
        CFRelease(l->vt);
        printf("RESULT %s captureFPS=%.1f ", v.name, frames / 6.0);
        @synchronized(p) {
            summarise("captureDelayMs", p->delay, p->nd);
        }
        printf("\nRESULT %s ", v.name);
        @synchronized(l) {
            summarise("encodeMs", l->ms, l->n);
            printf(" errors=%d dropped=%d", l->errors, l->dropped);
        }
        printf(" transferSnapshots=%d\n", transfer);
    }
    stopStream(s);
    CVPixelBufferRelease(ref);
    @synchronized(p) {
        if (p->first) {
            CVPixelBufferRelease(p->first);
            p->first = NULL;
        }
    }
    printf("\nDone. transferSnapshots counts 2 s of /usr/bin/sample snapshots (about 1,180) in VTPixelTransferSessionTransferImage;\n"
           "0 means VideoToolbox did not convert frames in that variant, -1 means sampling failed.\n");
}

// colourMode encodes one captured buffer twice as an IDR, with and without its
// CGColorSpace attachment, so the decoded pictures can be compared.
static void colourMode(SCDisplay *d, size_t w, size_t h) {
    waitEnter("Show something colourful and keep the screen still (a photo or a colourful web page), then press Enter here. "
              "The probe writes two single-frame recordings of your screen to the current directory.");
    LatProbe *p = [LatProbe new];
    SCStream *s = startStream(d, p, w, h, NO, CMTimeMake(3, 4 * kFPS));
    if (!s) {
        return;
    }
    CVPixelBufferRef ref = NULL;
    for (int i = 0; i < 50 && !ref; i++) {
        usleep(100000);
        @synchronized(p) {
            ref = p->first ? CVPixelBufferRetain(p->first) : NULL;
        }
    }
    stopStream(s);
    @synchronized(p) {
        if (p->first) {
            CVPixelBufferRelease(p->first);
            p->first = NULL;
        }
    }
    if (!ref) {
        printf("RESULT colour: no complete frame in 5 s\n");
        return;
    }
    logBuffer(ref);
    // Save the captured pixels as the reference. x420 stores each 10-bit sample
    // in the high bits of 16, the same layout as P010.
    if (CVPixelBufferGetPixelFormatType(ref) != kCVPixelFormatType_420YpCbCr10BiPlanarVideoRange) {
        printf("RESULT colour: unexpected pixel format\n");
        CVPixelBufferRelease(ref);
        return;
    }
    int sfd = open("probe-colour-source.yuv", O_WRONLY | O_CREAT | O_EXCL, 0600);
    if (sfd < 0) {
        perror("probe-colour-source.yuv");
        CVPixelBufferRelease(ref);
        return;
    }
    FILE *src = fdopen(sfd, "wb");
    CVPixelBufferLockBaseAddress(ref, kCVPixelBufferLock_ReadOnly);
    for (size_t pl = 0; pl < CVPixelBufferGetPlaneCount(ref); pl++) {
        const uint8_t *base = CVPixelBufferGetBaseAddressOfPlane(ref, pl);
        size_t row = CVPixelBufferGetWidthOfPlane(ref, pl) * (pl == 0 ? 2 : 4);
        size_t stride = CVPixelBufferGetBytesPerRowOfPlane(ref, pl);
        for (size_t y = 0; y < CVPixelBufferGetHeightOfPlane(ref, pl); y++) {
            fwrite(base + y * stride, 1, row, src);
        }
    }
    CVPixelBufferUnlockBaseAddress(ref, kCVPixelBufferLock_ReadOnly);
    fclose(src);
    printf("RESULT colour.source=probe-colour-source.yuv format=p010le size=%zux%zu\n", CVPixelBufferGetWidth(ref),
           CVPixelBufferGetHeight(ref));
    const char *names[2] = {"colour-attached", "colour-removed"};
    for (int i = 0; i < 2; i++) {
        if (i == 1) {
            CVBufferRemoveAttachment(ref, kCVImageBufferCGColorSpaceKey);
        }
        printf("\n== %s ==\n", names[i]);
        char path[64];
        snprintf(path, sizeof path, "probe-%s.h265", names[i]);
        int fd = open(path, O_WRONLY | O_CREAT | O_EXCL, 0600);
        if (fd < 0) {
            perror(path);
            break;
        }
        Enc *e = [Enc new];
        e->submitLock = [NSObject new];
        e->keyLog = [NSMutableArray array];
        e->syncTypes = [NSMutableSet set];
        e->nalLengths = [NSMutableSet set];
        e->refreshDone = dispatch_semaphore_create(0);
        e->maxTid = -1;
        e->out = fdopen(fd, "wb");
        e->t0 = nowMs();
        Variant v = {names[i], 0, NO, NO, NO};
        e->vt = makeLatSession((__bridge void *)e, onEncoded, (int32_t)w, (int32_t)h, v, ref);
        if (e->vt) {
            encodeFrame(e, ref, CMTimeMake(0, 1000000), YES);
            VTCompressionSessionCompleteFrames(e->vt, kCMTimeInvalid);
            @synchronized(e) {
                printf("RESULT %s frames=%d keyframes=%d bytes=%lld encodeMs=%.2f errors=%d\n", names[i], e->frames, e->keyframes, e->bytes,
                       e->encSum, e->errors);
            }
            VTCompressionSessionInvalidate(e->vt);
            CFRelease(e->vt);
        }
        fclose(e->out);
        printf("RESULT %s.file=%s\n", names[i], path);
    }
    CVPixelBufferRelease(ref);
    printf("\nDone. Compare each picture with the captured source, for example:\n"
           "  ffmpeg -hide_banner -f rawvideo -pix_fmt p010le -s %zux%zu -i probe-colour-source.yuv -i probe-colour-attached.h265 "
           "-lavfi \"[0:v][1:v]psnr\" -f null -\n",
           w, h);
}

int main(int argc, char **argv) {
    @autoreleasepool {
        BOOL fpsOnly = argc > 1 && strcmp(argv[1], "fps") == 0;
        BOOL latency = argc > 1 && strcmp(argv[1], "latency") == 0;
        BOOL colour = argc > 1 && strcmp(argv[1], "colour") == 0;
        setvbuf(stdout, NULL, _IOLBF, 0);
        printf("RESULT os=\"%s\"\n", NSProcessInfo.processInfo.operatingSystemVersionString.UTF8String);
        CGDirectDisplayID mainID = CGMainDisplayID();
        if (!CGPreflightScreenCaptureAccess()) {
            CGRequestScreenCaptureAccess();
            printf("Screen Recording permission is required. Enable it for this terminal in System Settings > Privacy & Security > "
                   "Screen & System Audio Recording, restart the terminal and run the probe again.\n");
            return 1;
        }
        __block SCShareableContent *content = nil;
        __block NSError *err = nil;
        dispatch_semaphore_t sem = dispatch_semaphore_create(0);
        [SCShareableContent getShareableContentWithCompletionHandler:^(SCShareableContent *c, NSError *e) {
          content = c;
          err = e;
          dispatch_semaphore_signal(sem);
        }];
        dispatch_semaphore_wait(sem, DISPATCH_TIME_FOREVER);
        if (err || content.displays.count == 0) {
            printf("RESULT displays error=\"%s\" count=%lu\n", err.localizedDescription.UTF8String, (unsigned long)content.displays.count);
            return 1;
        }
        SCDisplay *mainDisplay = nil;
        size_t pw = 0, ph = 0;
        for (SCDisplay *d in content.displays) {
            CGDisplayModeRef m = CGDisplayCopyDisplayMode(d.displayID);
            size_t w = m ? CGDisplayModeGetPixelWidth(m) : 0, h = m ? CGDisplayModeGetPixelHeight(m) : 0;
            if (m) {
                CGDisplayModeRelease(m);
            }
            printf("RESULT display id=%u points=%ldx%ld pixels=%zux%zu main=%d\n", d.displayID, (long)d.width, (long)d.height, w, h,
                   d.displayID == mainID);
            if (d.displayID == mainID) {
                mainDisplay = d;
                pw = w;
                ph = h;
            }
        }
        if (!mainDisplay || pw == 0 || ph == 0) {
            printf("RESULT mainDisplay missing\n");
            return 1;
        }
        if (colour) {
            colourMode(mainDisplay, pw, ph);
            return 0;
        }
        if (latency) {
            latencyMode(mainDisplay, pw, ph);
            return 0;
        }
        if (fpsOnly) {
            waitEnter("Start the motion page in a large Safari window and note its 'page fps' readout, then press Enter here.");
            fpsCase(mainDisplay, pw, ph, CMTimeMake(1, kFPS), "interval-1-60");
            fpsCase(mainDisplay, pw, ph, CMTimeMake(1, 120), "interval-1-120");
            fpsCase(mainDisplay, pw, ph, kCMTimeZero, "interval-zero");
            printf("\nDone. Also report the page fps shown by the motion page.\n");
            return 0;
        }
        runCase(mainDisplay, "standard-native", pw, ph, NO, NO, 6, YES);
        runCase(mainDisplay, "lowlatency-native", pw, ph, NO, YES, 6, YES);
        int heights[] = {1080, 720};
        for (int i = 0; i < 2; i++) {
            size_t h = (size_t)heights[i];
            if (h >= ph) {
                printf("RESULT scaled-%zup skipped: display is not taller than the target\n", h);
                continue;
            }
            size_t w = 2 * (size_t)llround((double)pw * (double)h / (double)ph / 2);
            char label[32];
            snprintf(label, sizeof label, "standard-%zup", h);
            runCase(mainDisplay, label, w, h, YES, NO, 4, NO);
        }
        printf("\nDone. Send back probe.log and the ffprobe output for each probe-*.h265 file.\n");
    }
    return 0;
}
