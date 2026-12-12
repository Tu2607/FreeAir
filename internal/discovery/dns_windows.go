package discovery

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const dnsCleanupTimeout = 2 * time.Second

var (
	dnsAPI                = windows.NewLazySystemDLL("dnsapi.dll")
	dnsConstructInstance  = dnsAPI.NewProc("DnsServiceConstructInstance")
	dnsFreeInstance       = dnsAPI.NewProc("DnsServiceFreeInstance")
	dnsRegisterService    = dnsAPI.NewProc("DnsServiceRegister")
	dnsCancelRegistration = dnsAPI.NewProc("DnsServiceRegisterCancel")
	dnsDeregisterService  = dnsAPI.NewProc("DnsServiceDeRegister")
	dnsCallbackAddress    = sync.OnceValue(func() uintptr { return windows.NewCallback(dnsCallback) })
	dnsNextQuery          atomic.Uintptr
	dnsPending            sync.Map // uintptr to chan dnsCompletion
)

// DNS_SERVICE_REGISTER_REQUEST and DNS_SERVICE_CANCEL from windns.h.
// Keep this block free of Go pointers so Windows can hold it while pinned.
type dnsNativeCall struct {
	request struct {
		version        uint32
		interfaceIndex uint32
		instance       uintptr
		callback       uintptr
		queryContext   uintptr
		credentials    uintptr
		unicastEnabled int32
	}
	cancel uintptr
}

type dnsOperation struct {
	native *dnsNativeCall
	pin    runtime.Pinner
	done   chan dnsCompletion
}

type dnsCompletion struct {
	status   windows.Errno
	instance uintptr
}

// Register publishes a single record using the Windows DNS client.
func Register(ctx context.Context, a Adapter, s Service) (func() error, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if a.Index <= 0 || uint64(a.Index) > math.MaxUint32 || !a.IP.Is4() || !a.IP.IsGlobalUnicast() {
		return nil, errors.New("DNS-SD requires a nonzero Windows interface index and an IPv4 address")
	}
	for _, proc := range []*windows.LazyProc{dnsConstructInstance, dnsFreeInstance, dnsRegisterService, dnsCancelRegistration, dnsDeregisterService} {
		if err := proc.Find(); err != nil {
			return nil, fmt.Errorf("Windows DNS-SD is unavailable: %w", err)
		}
	}
	host, hostErr := os.Hostname()
	if hostErr != nil {
		host = ""
	}
	target := dnsTarget(s, host)
	if target == "" {
		return nil, errors.Join(errors.New("no Windows DNS hostname or fallback device ID"), hostErr)
	}
	address := a.IP.As4()
	instance, err := dnsInstance(s, target, address)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		dnsFree(instance)
		return nil, err
	}
	op := newDNSOperation(uint32(a.Index), instance)
	if err := op.start(dnsRegisterService, &op.native.cancel); err != nil {
		op.release()
		return nil, err
	}
	var cleanupErr error
	select {
	case result := <-op.done:
		if ctx.Err() == nil {
			op.freeCopy(result)
			if result.status != 0 {
				op.release()
				return nil, fmt.Errorf("DnsServiceRegister completion: %w", result.status)
			}
			return sync.OnceValue(op.deregister), nil
		}
		cleanupErr = op.withdrawCanceledRegistration(result)
	case <-ctx.Done():
		cleanupErr = op.cancelRegistration()
	}
	if cleanupErr != nil {
		return nil, errors.Join(ctx.Err(), cleanupErr)
	}
	return nil, ctx.Err()
}

func dnsTarget(s Service, host string) string {
	if strings.TrimSpace(host) != "" {
		return host + ".local"
	}
	id := strings.ReplaceAll(s.TXT["deviceid"], ":", "")
	if s.Type == raopType {
		prefix, _, found := strings.Cut(s.Instance, "@")
		if found {
			id = prefix
		}
	}
	if !validDeviceID(id) {
		return ""
	}
	return "freeair-" + strings.ToLower(id) + ".local"
}

func dnsInstance(s Service, host string, address [4]byte) (uintptr, error) {
	if err := validateName(s.Instance); err != nil {
		return 0, fmt.Errorf("DNS-SD instance name: %w", err)
	}
	if s.Type != airPlayType && s.Type != raopType {
		return 0, fmt.Errorf("unsupported DNS-SD service type %q", s.Type)
	}
	name, err := windows.UTF16PtrFromString(s.Instance + "." + s.Type + ".local")
	if err != nil {
		return 0, fmt.Errorf("encode DNS-SD instance name: %w", err)
	}
	target, err := windows.UTF16PtrFromString(host)
	if err != nil {
		return 0, fmt.Errorf("encode DNS-SD host name: %w", err)
	}
	if len(s.TXT) == 0 {
		return 0, errors.New("DNS-SD requires TXT properties")
	}
	properties := make([]string, 0, len(s.TXT))
	for property := range s.TXT {
		properties = append(properties, property)
	}
	slices.Sort(properties)
	keys := make([]*uint16, len(properties))
	values := make([]*uint16, len(properties))
	for i, property := range properties {
		keys[i], err = windows.UTF16PtrFromString(property)
		if err != nil {
			return 0, fmt.Errorf("encode DNS-SD TXT key: %w", err)
		}
		values[i], err = windows.UTF16PtrFromString(s.TXT[property])
		if err != nil {
			return 0, fmt.Errorf("encode DNS-SD TXT value for %q: %w", property, err)
		}
	}
	// The constructor copies the input into one Windows-owned instance.
	instance, _, _ := dnsConstructInstance.Call(
		uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(target)),
		uintptr(unsafe.Pointer(&address)), 0, uintptr(s.Port), 0, 0,
		uintptr(len(keys)), uintptr(unsafe.Pointer(&keys[0])), uintptr(unsafe.Pointer(&values[0])),
	)
	if instance == 0 {
		return 0, errors.New("DnsServiceConstructInstance could not construct the DNS-SD record")
	}
	return instance, nil
}

func newDNSOperation(index uint32, instance uintptr) *dnsOperation {
	op := &dnsOperation{native: new(dnsNativeCall), done: make(chan dnsCompletion, 1)}
	op.pin.Pin(op.native)
	request := &op.native.request
	request.version = 1 // DNS_QUERY_REQUEST_VERSION1
	request.interfaceIndex = index
	request.instance = instance
	request.callback = dnsCallbackAddress()
	request.queryContext = dnsNextQuery.Add(1)
	return op
}

func (op *dnsOperation) start(proc *windows.LazyProc, cancel *uintptr) error {
	request := &op.native.request
	dnsPending.Store(request.queryContext, op.done)
	status, _, _ := proc.Call(uintptr(unsafe.Pointer(request)), uintptr(unsafe.Pointer(cancel)))
	if windows.Errno(status) == windows.DNS_REQUEST_PENDING {
		return nil
	}
	dnsPending.Delete(request.queryContext)
	return fmt.Errorf("%s: %w", proc.Name, windows.Errno(status))
}

func dnsCallback(status uint32, queryContext, instance uintptr) uintptr {
	if pending, ok := dnsPending.LoadAndDelete(queryContext); ok {
		pending.(chan dnsCompletion) <- dnsCompletion{windows.Errno(status), instance}
	} else {
		dnsFree(instance)
	}
	return 0
}

func dnsFree(instance uintptr) {
	if instance != 0 {
		dnsFreeInstance.Call(instance)
	}
}

func (op *dnsOperation) freeCopy(result dnsCompletion) {
	if result.instance != op.native.request.instance {
		dnsFree(result.instance)
	}
}

func (op *dnsOperation) release() {
	dnsFree(op.native.request.instance)
	op.pin.Unpin()
}

func (op *dnsOperation) cancelRegistration() error {
	select {
	case result := <-op.done:
		return op.withdrawCanceledRegistration(result)
	default:
	}
	status, _, _ := dnsCancelRegistration.Call(uintptr(unsafe.Pointer(&op.native.cancel)))
	timer := time.NewTimer(dnsCleanupTimeout)
	defer timer.Stop()
	select {
	case result := <-op.done:
		return op.withdrawCanceledRegistration(result)
	case <-timer.C:
		// Windows may still call back after this deadline. Preserve native
		// state and withdraw a registration that beat cancellation.
		go func() { _ = op.withdrawCanceledRegistration(<-op.done) }()
		if status != 0 {
			return fmt.Errorf("DnsServiceRegisterCancel: %w", windows.Errno(status))
		}
		return errors.New("Windows DNS-SD did not confirm cancellation before the cleanup deadline")
	}
}

func (op *dnsOperation) withdrawCanceledRegistration(result dnsCompletion) error {
	op.freeCopy(result)
	if result.status != 0 {
		op.release()
		return nil
	}
	return op.deregister()
}

func (op *dnsOperation) deregister() error {
	// Windows requires the original registration request and no cancel handle.
	if err := op.start(dnsDeregisterService, nil); err != nil {
		op.release()
		return err
	}
	timer := time.NewTimer(dnsCleanupTimeout)
	defer timer.Stop()
	select {
	case result := <-op.done:
		op.freeCopy(result)
		op.release()
		if result.status != 0 {
			return fmt.Errorf("DnsServiceDeRegister completion: %w", result.status)
		}
		return nil
	case <-timer.C:
		go func() {
			op.freeCopy(<-op.done)
			op.release()
		}()
		return errors.New("Windows DNS-SD did not confirm deregistration before the cleanup deadline")
	}
}
