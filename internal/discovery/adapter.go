package discovery

import (
	"fmt"
	"net/netip"
)

// Adapter is a snapshot. Compare the identity as well as the index, which Windows can reuse.
type Adapter struct {
	Index    int
	Name     string
	IP       netip.Addr
	Identity string
	Excluded string
}

func Select(all []Adapter, index int) (Adapter, error) {
	var chosen Adapter
	for _, a := range all {
		if index != 0 && index != a.Index {
			continue
		}
		if a.Excluded != "" {
			if index != 0 {
				return Adapter{}, fmt.Errorf("%s unavailable: %s", a.Name, a.Excluded)
			}
			continue
		}
		if a.Index <= 0 || !a.IP.Is4() || !a.IP.IsGlobalUnicast() {
			continue
		}
		if chosen.Index != 0 {
			return Adapter{}, fmt.Errorf("multiple eligible adapters: choose --interface <index> using --list-interfaces")
		}
		chosen = a
	}
	if chosen.Index == 0 {
		return Adapter{}, fmt.Errorf("no matching Private Ethernet or Wi-Fi adapter with one usable IPv4 address; see --list-interfaces")
	}
	return chosen, nil
}
