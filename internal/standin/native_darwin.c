#include <CoreFoundation/CoreFoundation.h>
#include <CoreGraphics/CoreGraphics.h>
#include <ColorSync/ColorSync.h>
#include <stdio.h>
#include "native.h"

static void describe(CFTypeRef value, char *out, size_t capacity) {
    if (!value) {
        snprintf(out, capacity, "absent");
    } else if (CFGetTypeID(value) == CFNumberGetTypeID()) {
        if (CFNumberIsFloatType(value)) {
            double real;
            CFNumberGetValue(value, kCFNumberDoubleType, &real);
            snprintf(out, capacity, "real (%.17g)", real);
        } else {
            CFStringRef decimal = CFStringCreateWithFormat(NULL, NULL, CFSTR("%@"), value);
            if (!decimal || !CFStringGetCString(decimal, out, capacity, kCFStringEncodingUTF8))
                snprintf(out, capacity, "unknown integer");
            if (decimal) CFRelease(decimal);
        }
    } else if (CFGetTypeID(value) == CFBooleanGetTypeID()) {
        snprintf(out, capacity, "%s", CFBooleanGetValue(value) ? "true" : "false");
    } else if (CFGetTypeID(value) == CFStringGetTypeID()) {
        out[0] = '"';
        if (!CFStringGetCString(value, out + 1, capacity - 1, kCFStringEncodingUTF8))
            snprintf(out, capacity, "oversized string");
    } else {
        snprintf(out, capacity, "unsupported type");
    }
}

int parseSaved(const void *bytes, size_t length, Saved *result) {
    CFDataRef data = CFDataCreate(NULL, bytes, length);
    if (!data) return 0;
    CFPropertyListRef plist = CFPropertyListCreateWithData(NULL, data, kCFPropertyListImmutable, NULL, NULL);
    CFRelease(data);
    if (!plist) return 0;
    int valid = CFGetTypeID(plist) == CFDictionaryGetTypeID();
    if (valid) {
        describe(CFDictionaryGetValue(plist, CFSTR("DefaultVFBWide")), result->width, sizeof result->width);
        describe(CFDictionaryGetValue(plist, CFSTR("DefaultVFBHigh")), result->height, sizeof result->height);
    }
    CFRelease(plist);
    return valid;
}

DisplayInfo mainDisplay(void) {
    DisplayInfo d = {0};
    CGDirectDisplayID display = CGMainDisplayID();
    if (!display || !CGDisplayIsActive(display)) return d;
    d.vendor = CGDisplayVendorNumber(display);
    d.model = CGDisplayModelNumber(display);
    CGDisplayModeRef mode = CGDisplayCopyDisplayMode(display);
    if (mode) {
        d.width = CGDisplayModeGetPixelWidth(mode);
        d.height = CGDisplayModeGetPixelHeight(mode);
        d.hz = CGDisplayModeGetRefreshRate(mode);
        CGDisplayModeRelease(mode);
    }
    CFUUIDRef uuid = CGDisplayCreateUUIDFromDisplayID(display);
    if (uuid) {
        CFDictionaryRef info = ColorSyncDeviceCopyDeviceInfo(kColorSyncDisplayDeviceClass, uuid);
        CFRelease(uuid);
        if (info) {
            CFStringRef name = CFDictionaryGetValue(info, kColorSyncDeviceDescription);
            if (name && CFGetTypeID(name) == CFStringGetTypeID() &&
                !CFStringGetCString(name, d.name, sizeof d.name, kCFStringEncodingUTF8))
                d.name[0] = 0;
            CFRelease(info);
        }
    }
    return d;
}
