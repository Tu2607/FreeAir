//go:build windows && amd64

package discovery

import (
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestDNSNativeRequestLayout(t *testing.T) {
	var block dnsNativeCall
	request := block.request
	if got := unsafe.Sizeof(request); got != 48 {
		t.Fatalf("DNS_SERVICE_REGISTER_REQUEST size = %d, want 48", got)
	}
	want := map[string][2]uintptr{
		"Version":                 {unsafe.Offsetof(request.version), 0},
		"InterfaceIndex":          {unsafe.Offsetof(request.interfaceIndex), 4},
		"pServiceInstance":        {unsafe.Offsetof(request.instance), 8},
		"pRegisterCompletion":     {unsafe.Offsetof(request.callback), 16},
		"pQueryContext":           {unsafe.Offsetof(request.queryContext), 24},
		"hCredentials":            {unsafe.Offsetof(request.credentials), 32},
		"unicastEnabled":          {unsafe.Offsetof(request.unicastEnabled), 40},
		"DNS_SERVICE_CANCEL":      {unsafe.Offsetof(block.cancel), 48},
		"DNS_SERVICE_CANCEL size": {unsafe.Sizeof(block.cancel), 8},
	}
	for field, offsets := range want {
		if offsets[0] != offsets[1] {
			t.Errorf("%s = %d, want %d", field, offsets[0], offsets[1])
		}
	}
}

func TestDNSCompletionCallback(t *testing.T) {
	query := dnsNextQuery.Add(1)
	done := make(chan dnsCompletion, 1)
	dnsPending.Store(query, done)
	t.Cleanup(func() { dnsPending.Delete(query) })
	status := windows.ERROR_CANCELLED
	syscall.SyscallN(dnsCallbackAddress(), uintptr(status), query, 0)
	select {
	case got := <-done:
		if got != (dnsCompletion{status: status}) {
			t.Fatalf("completion = %+v, want status %v", got, status)
		}
	default:
		t.Fatal("callback did not deliver completion")
	}
	if _, exists := dnsPending.Load(query); exists {
		t.Fatal("callback left completed operation in pending map")
	}
}

func TestDNSTarget(t *testing.T) {
	records, err := Records("Receiver", testIdentity(), 7000)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 {
		t.Fatalf("Records returned %d records, want one", len(records))
	}
	record := records[0]
	if got := dnsTarget(record, "Computer"); got != "Computer.local" {
		t.Errorf("target with a hostname = %q", got)
	}
	if got := dnsTarget(record, " \t"); got != "freeair-02aabbccddee.local" {
		t.Errorf("target without a hostname = %q", got)
	}
	if got := dnsTarget(Service{}, ""); got != "" {
		t.Errorf("target without a hostname or device ID = %q", got)
	}
}

func TestDNSInstance(t *testing.T) {
	services, err := Records("Receiver", testIdentity(), 7000)
	if err != nil {
		t.Fatal(err)
	}
	instance, err := dnsInstance(services[0], "freeair.local", [4]byte{192, 168, 1, 20})
	if err != nil {
		t.Fatal(err)
	}
	dnsFree(instance)
}
