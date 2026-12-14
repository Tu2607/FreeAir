//go:build freeair_001e || freeair_001f

package discovery

import (
	"fmt"
	"strings"
)

// FullRecordIdentity contains the persistent identities used by build 001E.
type FullRecordIdentity struct{ GroupID, PublicKey string }

// FullRecords constructs the 001E experimental AirPlay advertisement.
func FullRecords(name, id, pi, psi string, port uint16, identity FullRecordIdentity) ([]Service, error) {
	services, err := Records(name, id, pi, psi, port)
	if err != nil {
		return nil, err
	}
	if !validPairingID(identity.GroupID) || identity.GroupID == pi || identity.GroupID == psi {
		return nil, fmt.Errorf("invalid or colliding group ID")
	}
	if !validDiscoveryPublicKey(identity.PublicKey) {
		return nil, fmt.Errorf("invalid discovery public key")
	}
	txt := services[0].TXT
	txt["features"] = "0x7F8AD0,0x38BCB46"
	txt["flags"] = "0x244"
	txt["srcvers"] = "377.25.06"
	txt["protovers"] = "1.1"
	txt["acl"] = "0"
	txt["gcgl"] = "0"
	txt["rsf"] = "0x3"
	txt["gid"] = identity.GroupID
	txt["pk"] = identity.PublicKey
	txt["fv"] = "1.0"
	txt["fex"] = "0Ip/AEbLiwM"
	txt["act"] = "2"
	txt["at"] = "4"
	txt["igl"] = "0"
	txt["manufacturer"] = "FreeAir"
	txt["serialNumber"] = strings.ToUpper(id)
	return services, nil
}
