// Display-switch probe for spec 007, work step 1 (docs/specs/007-display-switch.md).
// It captures the main display, reports the error code when macOS stops the
// capture, then finds the new main display and starts again. It also reports every
// change of the screen lock. Pictures are discarded; nothing is recorded.
// It needs Screen Recording permission for the terminal that runs it.
//
// Build from the repository root:
//   mkdir -p build && clang -fobjc-arc -O2 -Wall -Wextra \
//     -framework Foundation -framework CoreGraphics -framework CoreMedia -framework CoreVideo \
//     -framework IOKit -framework ScreenCaptureKit \
//     tools/capture-probe/display-switch.m -o build/display-switch
// Run it, use the HDMI switch and the screen lock, then press Ctrl-C:
//   ./build/display-switch | tee build/display-switch.log
//
// Like freeair-host, it has no main run loop, because CoreGraphics can report
// outdated displays in such a process.
#import <CoreGraphics/CoreGraphics.h>
#import <CoreMedia/CoreMedia.h>
#import <CoreVideo/CoreVideo.h>
#import <Foundation/Foundation.h>
#import <IOKit/IOKitLib.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#include <stdatomic.h>
#include <stdio.h>
#include <time.h>

static const double retrySeconds = 0.1;
static const double sameDisplaySeconds = 3;  // then accept the display that was lost

static double now(void) { return (double)clock_gettime_nsec_np(CLOCK_UPTIME_RAW) / 1e9; }

static void say(NSString *format, ...) NS_FORMAT_FUNCTION(1, 2);
static void say(NSString *format, ...) {
    va_list args;
    va_start(args, format);
    NSString *text = [[NSString alloc] initWithFormat:format arguments:args];
    va_end(args);
    struct timespec t;
    struct tm local;
    clock_gettime(CLOCK_REALTIME, &t);
    localtime_r(&t.tv_sec, &local);
    printf("%02d:%02d:%02d.%03ld  %s\n", local.tm_hour, local.tm_min, local.tm_sec, t.tv_nsec / 1000000, text.UTF8String);
}

static NSString *describeError(NSError *e) {
    return e ? [NSString stringWithFormat:@"%@ code %ld (%@)", e.domain, (long)e.code, e.localizedDescription] : @"none";
}

// lockState reads two independent sources. Neither key is documented.
static NSString *lockState(void) {
    NSDictionary *session = CFBridgingRelease(CGSessionCopyCurrentDictionary());
    io_registry_entry_t root = IORegistryGetRootEntry(kIOMainPortDefault);
    id console = CFBridgingRelease(IORegistryEntryCreateCFProperty(root, CFSTR("IOConsoleLocked"), NULL, 0));
    IOObjectRelease(root);
    return [NSString stringWithFormat:@"session %@, CGSSessionScreenIsLocked %@, on console %@, IOConsoleLocked %@",
                                      session ? @"present" : @"missing", session[@"CGSSessionScreenIsLocked"] ?: @"absent",
                                      session[(__bridge NSString *)kCGSessionOnConsoleKey] ?: @"absent", console ?: @"absent"];
}

@interface Probe : NSObject <SCStreamOutput, SCStreamDelegate> {
  @public
    dispatch_semaphore_t ended;
    double lostAt;  // 0 for the first capture
    atomic_bool pictured;
}
@end

@implementation Probe
- (void)stream:(SCStream *)s didOutputSampleBuffer:(CMSampleBufferRef)sb ofType:(SCStreamOutputType)type {
    (void)s;
    if (type != SCStreamOutputTypeScreen || atomic_load(&pictured)) {
        return;
    }
    NSArray *attachments = (__bridge NSArray *)CMSampleBufferGetSampleAttachmentsArray(sb, false);
    NSNumber *status = [attachments.firstObject objectForKey:SCStreamFrameInfoStatus];
    CVPixelBufferRef pb = CMSampleBufferGetImageBuffer(sb);
    if (status.integerValue != SCFrameStatusComplete || !pb || atomic_exchange(&pictured, true)) {
        return;
    }
    NSString *after = lostAt > 0 ? [NSString stringWithFormat:@", %.0f ms after the loss", (now() - lostAt) * 1000] : @"";
    say(@"first picture %zux%zu%@", CVPixelBufferGetWidth(pb), CVPixelBufferGetHeight(pb), after);
}

- (void)stream:(SCStream *)s didStopWithError:(NSError *)error {
    (void)s;
    say(@"STOPPED: %@", describeError(error));
    say(@"  lock at that moment: %@", lockState());
    dispatch_semaphore_signal(ended);
}
@end

static SCShareableContent *lookup(NSError **error) {
    __block SCShareableContent *content = nil;
    __block NSError *failure = nil;
    dispatch_semaphore_t done = dispatch_semaphore_create(0);
    [SCShareableContent getShareableContentWithCompletionHandler:^(SCShareableContent *c, NSError *e) {
      content = c;
      failure = e;
      dispatch_semaphore_signal(done);
    }];
    if (dispatch_semaphore_wait(done, dispatch_time(DISPATCH_TIME_NOW, 5 * NSEC_PER_SEC)) != 0) {
        *error = [NSError errorWithDomain:@"probe: lookup timed out" code:0 userInfo:nil];
        return nil;
    }
    *error = failure;
    return content;
}

// findMain repeats the lookup until macOS lists a main display other than lost,
// and reports every change in the answer.
static SCDisplay *findMain(CGDirectDisplayID lost, double lostAt) {
    NSString *previous = @"";
    for (;;) {
        @autoreleasepool {
            double began = now();
            NSError *error = nil;
            SCShareableContent *content = lookup(&error);
            double took = now() - began;
            SCDisplay *mainDisplay = nil;
            NSMutableString *answer = [NSMutableString string];
            for (SCDisplay *d in content.displays) {
                BOOL isMain = CGPointEqualToPoint(d.frame.origin, CGPointZero);
                if (isMain) {
                    mainDisplay = d;
                }
                [answer appendFormat:@"[ID %u, %ldx%ld points%@%@] ", d.displayID, (long)d.width, (long)d.height,
                                     isMain ? @", main" : @"", d.displayID == lost ? @", the lost display" : @""];
            }
            if (!content) {
                [answer appendFormat:@"failed: %@ ", describeError(error)];
            } else if (content.displays.count == 0) {
                [answer appendString:@"no displays "];
            }
            [answer appendFormat:@"| CoreGraphics main ID %u", CGMainDisplayID()];
            if (lost) {
                [answer appendFormat:@", lost display online %d", CGDisplayIsOnline(lost) != 0];
            }
            if (![answer isEqualToString:previous]) {
                NSString *after = lostAt > 0 ? [NSString stringWithFormat:@" %.0f ms after the loss", (now() - lostAt) * 1000] : @"";
                say(@"lookup%@ (took %.0f ms): %@", after, took * 1000, answer);
                previous = answer;
            }
            if (mainDisplay && (mainDisplay.displayID != lost || now() - lostAt > sameDisplaySeconds)) {
                return mainDisplay;
            }
        }
        [NSThread sleepForTimeInterval:retrySeconds];
    }
}

// capture runs until macOS stops it or refuses to start it.
static void capture(SCDisplay *display, double lostAt, dispatch_queue_t queue) {
    SCContentFilter *filter = [[SCContentFilter alloc] initWithDisplay:display excludingWindows:@[]];
    SCStreamConfiguration *config = [SCStreamConfiguration new];
    config.width = (size_t)lround(filter.contentRect.size.width * filter.pointPixelScale);
    config.height = (size_t)lround(filter.contentRect.size.height * filter.pointPixelScale);
    config.minimumFrameInterval = CMTimeMake(3, 4 * 60);  // the remaining settings match freeair-host
    config.queueDepth = 4;
    config.showsCursor = YES;
    config.pixelFormat = kCVPixelFormatType_420YpCbCr10BiPlanarVideoRange;
    config.colorMatrix = kCVImageBufferYCbCrMatrix_ITU_R_601_4;
    config.colorSpaceName = kCGColorSpaceSRGB;

    Probe *p = [Probe new];
    p->ended = dispatch_semaphore_create(0);
    p->lostAt = lostAt;
    SCStream *stream = [[SCStream alloc] initWithFilter:filter configuration:config delegate:p];
    NSError *error = nil;
    if (![stream addStreamOutput:p type:SCStreamOutputTypeScreen sampleHandlerQueue:queue error:&error]) {
        say(@"START FAILED: add output: %@", describeError(error));
        return;
    }
    say(@"starting capture of display %u at %zux%zu", display.displayID, config.width, config.height);
    [stream startCaptureWithCompletionHandler:^(NSError *e) {
      if (e) {
          say(@"START FAILED: %@", describeError(e));
          say(@"  lock at that moment: %@", lockState());
          dispatch_semaphore_signal(p->ended);
      }
    }];
    dispatch_semaphore_wait(p->ended, DISPATCH_TIME_FOREVER);
}

int main(void) {
    @autoreleasepool {
        setvbuf(stdout, NULL, _IOLBF, 0);
        CGMainDisplayID();  // initializes the window server connection
        if (!CGPreflightScreenCaptureAccess()) {
            fprintf(stderr, "Screen Recording permission is required. Allow it for this terminal in System Settings > "
                            "Privacy & Security > Screen & System Audio Recording, then restart the terminal.\n");
            return 1;
        }
        say(@"macOS %@", NSProcessInfo.processInfo.operatingSystemVersionString);

        dispatch_source_t timer =
            dispatch_source_create(DISPATCH_SOURCE_TYPE_TIMER, 0, 0, dispatch_queue_create("probe.lock", DISPATCH_QUEUE_SERIAL));
        dispatch_source_set_timer(timer, DISPATCH_TIME_NOW, 100 * NSEC_PER_MSEC, 10 * NSEC_PER_MSEC);
        __block NSString *previous = @"";
        dispatch_source_set_event_handler(timer, ^{
          @autoreleasepool {
              NSString *state = lockState();
              if (![state isEqualToString:previous]) {
                  say(@"LOCK: %@", state);
                  previous = state;
              }
          }
        });
        dispatch_resume(timer);

        dispatch_queue_t queue = dispatch_queue_create("probe.capture", DISPATCH_QUEUE_SERIAL);
        CGDirectDisplayID lost = 0;
        double lostAt = 0;
        for (;;) {
            @autoreleasepool {
                SCDisplay *display = findMain(lost, lostAt);
                capture(display, lostAt, queue);
                lost = display.displayID;
                lostAt = now();
            }
        }
    }
}
