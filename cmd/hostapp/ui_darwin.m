// The window of the Mac app. It shows what Go tells it and reports events. All
// decisions are in app.go.
#import <AppKit/AppKit.h>

#include "_cgo_export.h"
#include "ui_darwin.h"

static const CGFloat fieldWidth = 340;
static const unsigned short escapeKey = 53;

@interface Window : NSObject <NSApplicationDelegate, NSWindowDelegate>
@end

@implementation Window {
@public
    NSWindow *window;
    NSPopUpButton *address;
    NSTextField *port;
    NSButton *action;
    NSButton *pair;
    NSTextField *status;
    NSPopUpButton *standIn;
    NSButton *undo;
    NSTextField *standInNote;
    NSMutableDictionary<NSNumber *, NSAlert *> *questions;
    BOOL quitting;  // macOS waits for uiQuit
}

- (instancetype)init {
    self = [super init];
    questions = [NSMutableDictionary dictionary];
    address = [[NSPopUpButton alloc] initWithFrame:NSZeroRect pullsDown:NO];
    port = [NSTextField textFieldWithString:@""];
    action = [NSButton buttonWithTitle:@"Start" target:self action:@selector(act:)];
    pair = [NSButton buttonWithTitle:@"Pair…" target:self action:@selector(pair:)];
    status = [NSTextField wrappingLabelWithString:@""];
    standIn = [[NSPopUpButton alloc] initWithFrame:NSZeroRect pullsDown:NO];
    [standIn addItemsWithTitles:@[ @"1440p", @"macOS default" ]];
    standIn.target = self;
    standIn.action = @selector(standIn:);
    undo = [NSButton buttonWithTitle:@"Undo…" target:self action:@selector(undo:)];
    standInNote = [NSTextField wrappingLabelWithString:@""];
    standInNote.font = [NSFont systemFontOfSize:NSFont.smallSystemFontSize];
    standInNote.textColor = NSColor.secondaryLabelColor;
    address.accessibilityLabel = @"Address";
    port.accessibilityLabel = @"Port";
    standIn.accessibilityLabel = @"Stand-in display";

    NSBox *line = [[NSBox alloc] init];
    line.boxType = NSBoxSeparator;
    NSGridView *grid = [NSGridView gridViewWithViews:@[
        @[ [NSTextField labelWithString:@"Address"], address ],
        @[ [NSTextField labelWithString:@"Port"], port ],
        @[ NSGridCell.emptyContentView, [NSStackView stackViewWithViews:@[ action, pair ]] ],
        @[ [NSTextField labelWithString:@"Status"], status ],
        @[ line ],
        @[ [NSTextField labelWithString:@"Stand-in display"], [NSStackView stackViewWithViews:@[ standIn, undo ]] ],
        @[ NSGridCell.emptyContentView, standInNote ],
    ]];
    grid.rowSpacing = 12;
    grid.columnSpacing = 10;
    grid.rowAlignment = NSGridRowAlignmentFirstBaseline;
    [grid columnAtIndex:0].xPlacement = NSGridCellPlacementTrailing;
    [grid rowAtIndex:3].topPadding = 4;
    [grid mergeCellsInHorizontalRange:NSMakeRange(0, 2) verticalRange:NSMakeRange(4, 1)];
    [grid cellAtColumnIndex:0 rowIndex:4].xPlacement = NSGridCellPlacementFill;
    grid.translatesAutoresizingMaskIntoConstraints = NO;

    window = [[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, 500, 300)
                                         styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable
                                           backing:NSBackingStoreBuffered
                                             defer:NO];
    window.title = @"FreeAir";
    window.releasedWhenClosed = NO;
    window.delegate = self;
    NSView *content = window.contentView;
    [content addSubview:grid];
    for (NSTextField *text in @[ status, standInNote ]) {
        text.preferredMaxLayoutWidth = fieldWidth;
        [text.widthAnchor constraintEqualToConstant:fieldWidth].active = YES;
    }
    [NSLayoutConstraint activateConstraints:@[
        [grid.leadingAnchor constraintEqualToAnchor:content.leadingAnchor constant:20],
        [grid.trailingAnchor constraintEqualToAnchor:content.trailingAnchor constant:-20],
        [grid.topAnchor constraintEqualToAnchor:content.topAnchor constant:20],
        [grid.bottomAnchor constraintEqualToAnchor:content.bottomAnchor constant:-20],
        [port.widthAnchor constraintEqualToConstant:90],
        [address.widthAnchor constraintGreaterThanOrEqualToConstant:200],
        [status.heightAnchor constraintGreaterThanOrEqualToConstant:52],  // three lines, so the window rarely resizes
    ]];
    return self;
}

- (const char *)addressText { return address.titleOfSelectedItem.UTF8String ?: ""; }
- (const char *)portText { return port.stringValue.UTF8String; }

// The second click of a double click must not press the button that replaced the
// first one.
static BOOL repeated(void) {
    NSEvent *event = NSApp.currentEvent;
    return (event.type == NSEventTypeLeftMouseUp || event.type == NSEventTypeLeftMouseDown) && event.clickCount > 1;
}

- (void)act:(id)sender {
    (void)sender;
    if (!repeated()) uiGoAct((char *)self.addressText, (char *)self.portText);
}

- (void)pair:(id)sender {
    (void)sender;
    if (!repeated()) uiGoPair((char *)self.addressText, (char *)self.portText);
}

- (void)standIn:(id)sender {
    (void)sender;
    uiGoStandIn((int)standIn.indexOfSelectedItem);
}

- (void)undo:(id)sender {
    (void)sender;
    if (!repeated()) uiGoUndo();
}

- (void)applicationDidFinishLaunching:(NSNotification *)notification {
    (void)notification;
    [window center];
    [window makeKeyAndOrderFront:nil];
    [NSApp activate];
}

- (void)windowDidBecomeKey:(NSNotification *)notification {
    (void)notification;
    uiGoActive((char *)self.addressText);
}

// Closing the window quits the app, which can still be refused.
- (BOOL)windowShouldClose:(NSWindow *)sender {
    (void)sender;
    [NSApp terminate:nil];
    return NO;
}

- (NSApplicationTerminateReply)applicationShouldTerminate:(NSApplication *)sender {
    (void)sender;
    if (quitting) return NSTerminateCancel;  // the first request is still open
    quitting = YES;
    uiGoQuit((char *)self.addressText, (char *)self.portText);
    return NSTerminateLater;
}

- (BOOL)applicationSupportsSecureRestorableState:(NSApplication *)app {
    (void)app;
    return YES;
}

- (void)ask:(NSNumber *)question title:(NSString *)title text:(NSString *)text yes:(NSString *)yes no:(NSString *)no {
    NSAlert *alert = [[NSAlert alloc] init];
    alert.messageText = title;
    // Fingerprints would wrap in the narrow text of an alert.
    NSTextField *details = [NSTextField wrappingLabelWithString:text];
    details.preferredMaxLayoutWidth = 400;
    details.frame = (NSRect){NSZeroPoint, {400, [details sizeThatFits:NSMakeSize(400, CGFLOAT_MAX)].height}};
    alert.accessoryView = details;
    // The first button is the default, but macOS gives one named Cancel only the
    // Escape key.
    [alert addButtonWithTitle:no].keyEquivalent = @"\r";
    [alert addButtonWithTitle:yes].keyEquivalent = @"";
    // macOS would otherwise ignore requests to quit while the question is open.
    alert.window.preventsApplicationTerminationWhenModal = NO;

    NSWindow *parent = window, *sheet = alert.window;
    // Return already means no. Escape does too.
    id monitor = [NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskKeyDown
                                                       handler:^NSEvent *(NSEvent *event) {
                                                         if (event.window != sheet || event.keyCode != escapeKey) return event;
                                                         [parent endSheet:sheet returnCode:NSAlertFirstButtonReturn];
                                                         return nil;
                                                       }];
    questions[question] = alert;
    [NSApp unhide:nil];
    [window deminiaturize:nil];
    [window makeKeyAndOrderFront:nil];
    [NSApp activate];
    [NSApp requestUserAttention:NSCriticalRequest];  // in case macOS keeps another app in front
    [alert beginSheetModalForWindow:window
                  completionHandler:^(NSModalResponse response) {
                    [NSEvent removeMonitor:monitor];
                    [self->questions removeObjectForKey:question];
                    uiGoAnswer(question.unsignedLongLongValue, response == NSAlertSecondButtonReturn);
                  }];
}

@end

static Window *ui;

static NSMenuItem *submenu(NSMenu *bar, NSString *title) {
    NSMenuItem *item = [bar addItemWithTitle:title action:nil keyEquivalent:@""];
    item.submenu = [[NSMenu alloc] initWithTitle:title];
    return item;
}

static NSMenu *menuBar(void) {
    NSMenu *bar = [[NSMenu alloc] init];
    NSMenu *app = submenu(bar, @"FreeAir").submenu;
    [app addItemWithTitle:@"Hide FreeAir" action:@selector(hide:) keyEquivalent:@"h"];
    [app addItemWithTitle:@"Hide Others" action:@selector(hideOtherApplications:) keyEquivalent:@"h"].keyEquivalentModifierMask =
        NSEventModifierFlagCommand | NSEventModifierFlagOption;
    [app addItemWithTitle:@"Show All" action:@selector(unhideAllApplications:) keyEquivalent:@""];
    [app addItem:NSMenuItem.separatorItem];
    [app addItemWithTitle:@"Quit FreeAir" action:@selector(terminate:) keyEquivalent:@"q"];
    // Copy and paste reach the port field only through these items.
    NSMenu *edit = submenu(bar, @"Edit").submenu;
    [edit addItemWithTitle:@"Undo" action:NSSelectorFromString(@"undo:") keyEquivalent:@"z"];
    [edit addItem:NSMenuItem.separatorItem];
    [edit addItemWithTitle:@"Cut" action:@selector(cut:) keyEquivalent:@"x"];
    [edit addItemWithTitle:@"Copy" action:@selector(copy:) keyEquivalent:@"c"];
    [edit addItemWithTitle:@"Paste" action:@selector(paste:) keyEquivalent:@"v"];
    [edit addItemWithTitle:@"Select All" action:@selector(selectAll:) keyEquivalent:@"a"];
    NSMenu *windows = submenu(bar, @"Window").submenu;
    [windows addItemWithTitle:@"Close" action:@selector(performClose:) keyEquivalent:@"w"];
    [windows addItemWithTitle:@"Minimize" action:@selector(performMiniaturize:) keyEquivalent:@"m"];
    NSApp.windowsMenu = windows;
    return bar;
}

int uiRun(void) {
    @autoreleasepool {
        NSApplication *app = NSApplication.sharedApplication;
        app.activationPolicy = NSApplicationActivationPolicyRegular;
        app.mainMenu = menuBar();
        ui = [[Window alloc] init];
        app.delegate = ui;
        [app run];
    }
    return 0;
}

static void onMain(dispatch_block_t block) { dispatch_async(dispatch_get_main_queue(), block); }

void uiShow(UIView view) {
    @autoreleasepool {
        NSString *action = @(view.action), *status = @(view.status), *note = @(view.standInNote);
        BOOL actionOn = view.actionOn, idle = view.idle, standInOn = view.standInOn, undo = view.undo;
        NSInteger standIn = view.standIn;
        onMain(^{
          ui->address.enabled = ui->port.enabled = ui->pair.enabled = idle;
          ui->action.title = action;
          ui->action.enabled = actionOn;
          ui->action.keyEquivalent = idle ? @"\r" : @"";  // Return must not stop a stream
          ui->status.stringValue = status;
          [ui->standIn selectItemAtIndex:standIn];
          ui->standIn.enabled = standInOn;
          ui->undo.hidden = !undo;
          ui->undo.enabled = idle;
          ui->standInNote.stringValue = note;
          ui->standInNote.hidden = note.length == 0;
        });
    }
}

void uiAddresses(const char *lines, const char *selected) {
    @autoreleasepool {
        NSArray<NSString *> *list = *lines ? [@(lines) componentsSeparatedByString:@"\n"] : @[];
        NSString *title = @(selected);
        onMain(^{
          [ui->address removeAllItems];
          [ui->address addItemsWithTitles:list];
          [ui->address selectItemWithTitle:title];
        });
    }
}

void uiPort(const char *text) {
    @autoreleasepool {
        NSString *port = @(text);
        onMain(^{ ui->port.stringValue = port; });
    }
}

void uiAsk(uint64_t id, const char *title, const char *text, const char *yes, const char *no) {
    @autoreleasepool {
        NSString *t = @(title), *body = @(text), *y = @(yes), *n = @(no);
        onMain(^{ [ui ask:@(id) title:t text:body yes:y no:n]; });
    }
}

void uiDismiss(uint64_t id) {
    onMain(^{
      NSAlert *alert = ui->questions[@(id)];
      if (alert) [ui->window endSheet:alert.window returnCode:NSAlertFirstButtonReturn];
    });
}

void uiQuit(int ok) {
    onMain(^{
      ui->quitting = NO;
      [NSApp replyToApplicationShouldTerminate:ok != 0];
    });
}

void *uiBeginActivity(void) {
    @autoreleasepool {
        id activity = [NSProcessInfo.processInfo
            beginActivityWithOptions:NSActivityUserInitiatedAllowingIdleSystemSleep | NSActivityLatencyCritical
                              reason:@"Sending the screen to a PC"];
        return (void *)CFBridgingRetain(activity);
    }
}

void uiEndActivity(void *activity) {
    @autoreleasepool {
        [NSProcessInfo.processInfo endActivity:CFBridgingRelease(activity)];
    }
}
