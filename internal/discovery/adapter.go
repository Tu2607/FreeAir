package discovery

import (
	"fmt"
	"net/netip"
)

const (
	Private = "Private"
	Public  = "Public"
)

// Adapter is a snapshot. Compare the identity as well as the index, which Windows can reuse.
type Adapter struct {
	Index    int
	Name     string
	IP       netip.Addr
	Identity string
	Profile  string
	Excluded string
}

func Select(all []Adapter, index int, allowPublic bool) (Adapter, error) {
	if allowPublic && index <= 0 {
		return Adapter{}, fmt.Errorf("--allow-public requires an explicit positive --interface index")
	}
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
		if a.Profile != Private && !(allowPublic && a.Profile == Public) {
			if index != 0 && a.Profile == Public {
				return Adapter{}, fmt.Errorf("%s has a Public profile; on a trusted LAN use --interface %d --allow-public", a.Name, index)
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
		return Adapter{}, fmt.Errorf("no eligible Ethernet or Wi-Fi adapter with one usable IPv4 address; see --list-interfaces")
	}
	return chosen, nil
}
