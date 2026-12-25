// C interface between the app and its AppKit window in ui_darwin.m. Every
// function except uiRun may be called from any thread and returns at once. The
// window copies all text.
#pragma once

#include <stdint.h>

typedef struct {
    const char *action;  // title of the main button
    int actionOn;
    int idle;  // the fields and the other buttons can be used
    const char *status;
    int standIn;  // index in the stand-in list, or -1
    int standInOn;
    const char *standInNote;
    int undo;
} UIView;

// uiRun shows the window and runs the app on the main thread. AppKit normally
// ends the process itself. The result is an exit status.
int uiRun(void);

void uiShow(UIView view);
void uiAddresses(const char *lines, const char *selected);
void uiPort(const char *text);

// uiAsk shows a question on the window. No is the default. uiGoAnswer delivers
// the answer, also after uiDismiss, which answers no.
void uiAsk(uint64_t id, const char *title, const char *text, const char *yes, const char *no);
void uiDismiss(uint64_t id);

// uiQuit answers uiGoQuit.
void uiQuit(int ok);

// uiBeginActivity keeps macOS from slowing the app down in the background until
// uiEndActivity. The Mac may still go to sleep when it is idle.
void *uiBeginActivity(void);
void uiEndActivity(void *activity);
