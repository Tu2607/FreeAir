package discovery

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Network List Manager is a COM API. Keep all its objects on one initialized
// thread and return only value snapshots. Slot numbers follow netlistmgr.h,
// including the seven inherited IUnknown and IDispatch methods.
type comObject struct{ table *[19]uintptr }

func (o *comObject) release() { syscall.SyscallN(o.table[2], uintptr(unsafe.Pointer(o))) }
func (o *comObject) get(slot int, out unsafe.Pointer) error {
	hr, _, _ := syscall.SyscallN(o.table[slot], uintptr(unsafe.Pointer(o)), uintptr(out))
	if hr != 0 {
		return fmt.Errorf("network property %d: HRESULT %#x", slot, uint32(hr))
	}
	return nil
}

type profile struct {
	network  windows.GUID
	category string
}

var createInstance = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")

func networkProfiles() (map[windows.GUID]profile, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// S_FALSE means COM is already initialized and still needs balancing.
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil && err != syscall.Errno(1) {
		return nil, err
	}
	defer windows.CoUninitialize()
	class := windows.GUID{Data1: 0xdcb00c01, Data2: 0x570f, Data3: 0x4a9b, Data4: [8]byte{0x8d, 0x69, 0x19, 0x9f, 0xdb, 0xa5, 0x72, 0x3b}}
	iid := class
	iid.Data1 = 0xdcb00000
	var manager, enum *comObject
	hr, _, _ := createInstance.Call(uintptr(unsafe.Pointer(&class)), 0, 1|4, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&manager)))
	if hr != 0 {
		return nil, fmt.Errorf("create Network List Manager: HRESULT %#x", uint32(hr))
	}
	defer manager.release()
	if err := manager.get(9, unsafe.Pointer(&enum)); err != nil {
		return nil, err
	} // GetNetworkConnections
	defer enum.release()
	profiles := make(map[windows.GUID]profile)
	for {
		var conn *comObject
		var fetched uint32
		hr, _, _ = syscall.SyscallN(enum.table[8], uintptr(unsafe.Pointer(enum)), 1, uintptr(unsafe.Pointer(&conn)), uintptr(unsafe.Pointer(&fetched)))
		if hr == 1 {
			return profiles, nil
		}
		if hr != 0 || fetched != 1 || conn == nil {
			return nil, fmt.Errorf("enumerate connections: HRESULT %#x", uint32(hr))
		}
		id, p, err := connectionProfile(conn)
		conn.release()
		if err != nil {
			return nil, err
		}
		if prev, ok := profiles[id]; ok && prev != p {
			p = profile{}
		}
		profiles[id] = p
	}
}

func connectionProfile(conn *comObject) (windows.GUID, profile, error) {
	var id windows.GUID
	var p profile
	var network *comObject
	if err := conn.get(12, unsafe.Pointer(&id)); err != nil {
		return id, p, err
	} // GetAdapterId
	if err := conn.get(7, unsafe.Pointer(&network)); err != nil {
		return id, p, err
	} // GetNetwork
	defer network.release()
	if err := network.get(11, unsafe.Pointer(&p.network)); err != nil {
		return id, p, err
	} // GetNetworkId
	var category uint32
	if err := network.get(18, unsafe.Pointer(&category)); err != nil {
		return id, p, err
	} // GetCategory
	switch category {
	case 0: // NLM_NETWORK_CATEGORY_PUBLIC
		p.category = Public
	case 1: // NLM_NETWORK_CATEGORY_PRIVATE
		p.category = Private
	}
	return id, p, nil
}
