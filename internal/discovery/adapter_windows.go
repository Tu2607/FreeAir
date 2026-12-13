package discovery

import (
	"fmt"
	"net"
	"net/netip"

	"golang.org/x/sys/windows"
)

func Adapters() ([]Adapter, error) {
	profiles, err := networkProfiles()
	if err != nil {
		return nil, fmt.Errorf("cannot verify Windows network profiles: %w", err)
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var all []Adapter
	for _, i := range interfaces {
		a := Adapter{Index: i.Index, Name: i.Name}
		row := windows.MibIfRow2{InterfaceIndex: uint32(i.Index)}
		switch {
		case i.Index <= 0 || i.Flags&net.FlagUp == 0 || i.Flags&net.FlagMulticast == 0:
			a.Excluded = "down or multicast unavailable"
		case windows.GetIfEntry2Ex(0, &row) != nil:
			a.Excluded = "cannot verify adapter"
		case row.InterfaceAndOperStatusFlags&1 == 0 || (row.Type != 6 && row.Type != 71) || row.TunnelType != 0 || row.PhysicalMediumType == 10:
			// HardwareInterface flag, Ethernet / IEEE 802.11, excluding Bluetooth.
			a.Excluded = "requires physical Ethernet or Wi-Fi"
		default:
			profile := profiles[row.InterfaceGuid]
			if profile.category == "" || profile.network == (windows.GUID{}) {
				a.Excluded = "Windows profile is not verified Public or Private"
				break
			}
			a.Profile = profile.category
			a.Identity = row.InterfaceGuid.String() + profile.network.String()
			addrs, err := i.Addrs()
			if err != nil {
				a.Excluded = "cannot read addresses"
				break
			}
			for _, addr := range addrs {
				p, err := netip.ParsePrefix(addr.String())
				if err != nil || !p.Addr().Is4() || !p.Addr().IsGlobalUnicast() {
					continue
				}
				if a.IP.IsValid() {
					a.Excluded = "multiple IPv4 addresses"
					break
				}
				a.IP = p.Addr()
			}
			if !a.IP.IsValid() {
				a.Excluded = "no usable IPv4 address"
			}
		}
		all = append(all, a)
	}
	return all, nil
}
