//go:build cgo

package main

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework AppKit
#include <stdlib.h>
#include "ui_darwin.h"
*/
import "C"

import (
	"context"
	"os"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"freeair/internal/standin"
)

// AppKit needs the main thread.
func init() { runtime.LockOSThread() }

var theApp *app

func main() {
	theApp = newApp(new(window), realSystem(stayActive))
	go theApp.launch()
	os.Exit(int(C.uiRun()))
}

func stayActive() func() {
	activity := C.uiBeginActivity()
	return func() { C.uiEndActivity(activity) }
}

// window passes the app's calls to AppKit.
type window struct{}

// standInChoices are in the order of the window's list.
var standInChoices = []standin.Kind{standin.QHD, standin.Default}

func (*window) Show(v view) {
	action, status, note := C.CString(v.Action), C.CString(v.Status), C.CString(v.StandInNote)
	defer C.free(unsafe.Pointer(action))
	defer C.free(unsafe.Pointer(status))
	defer C.free(unsafe.Pointer(note))
	selected := -1
	for i, kind := range standInChoices {
		if kind == v.StandIn {
			selected = i
		}
	}
	C.uiShow(C.UIView{
		action: action, actionOn: cBool(v.ActionOn), idle: cBool(v.Idle), status: status,
		standIn: C.int(selected), standInOn: cBool(v.StandInOn), standInNote: note, undo: cBool(v.Undo),
	})
}

func cBool(b bool) C.int {
	if b {
		return 1
	}
	return 0
}

func (*window) Addresses(list []string, selected string) {
	lines, title := C.CString(strings.Join(list, "\n")), C.CString(selected)
	defer C.free(unsafe.Pointer(lines))
	defer C.free(unsafe.Pointer(title))
	C.uiAddresses(lines, title)
}

func (*window) Port(text string) {
	port := C.CString(text)
	defer C.free(unsafe.Pointer(port))
	C.uiPort(port)
}

func (*window) Quit(ok bool) { C.uiQuit(cBool(ok)) }

// answers holds the open questions.
var answers = struct {
	sync.Mutex
	next uint64
	open map[uint64]chan bool
}{open: map[uint64]chan bool{}}

func (*window) Ask(ctx context.Context, q question) bool {
	answer := make(chan bool, 1)
	answers.Lock()
	answers.next++
	id := answers.next
	answers.open[id] = answer
	answers.Unlock()

	title, text, yes, no := C.CString(q.Title), C.CString(q.Text), C.CString(q.Yes), C.CString(q.No)
	C.uiAsk(C.uint64_t(id), title, text, yes, no)
	for _, s := range []*C.char{title, text, yes, no} {
		C.free(unsafe.Pointer(s))
	}
	select {
	case ok := <-answer:
		return ok && ctx.Err() == nil
	case <-ctx.Done():
		C.uiDismiss(C.uint64_t(id)) // answers no, which nobody waits for
		return false
	}
}

//export uiGoAnswer
func uiGoAnswer(id C.uint64_t, yes C.int) {
	answers.Lock()
	defer answers.Unlock()
	answers.open[uint64(id)] <- yes != 0
	delete(answers.open, uint64(id))
}

// The window's events arrive on the main thread and must not hold it up.

//export uiGoAct
func uiGoAct(address, port *C.char) { go theApp.act(C.GoString(address), C.GoString(port)) }

//export uiGoPair
func uiGoPair(address, port *C.char) { go theApp.pair(C.GoString(address), C.GoString(port)) }

//export uiGoStandIn
func uiGoStandIn(index C.int) { go theApp.changeStandIn(standInChoices[index]) }

//export uiGoUndo
func uiGoUndo() { go theApp.undoStandIn() }

//export uiGoActive
func uiGoActive(address *C.char) { go theApp.refresh(C.GoString(address)) }

//export uiGoQuit
func uiGoQuit(address, port *C.char) { go theApp.quit(C.GoString(address), C.GoString(port)) }
