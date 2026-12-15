package session

import (
	"errors"
	"fmt"
)

// TLV8 item types used by HomeKit-style pairing.
const (
	tlvMethod        = 0x00
	tlvIdentifier    = 0x01
	tlvSalt          = 0x02
	tlvPublicKey     = 0x03
	tlvProof         = 0x04
	tlvEncryptedData = 0x05
	tlvState         = 0x06
	tlvError         = 0x07
	tlvSignature     = 0x0a
	tlvFlags         = 0x13
)

// TLV8 error codes.
const (
	errCodeUnknown        = 0x01
	errCodeAuthentication = 0x02
	errCodeBackoff        = 0x03
	errCodeMaxTries       = 0x05
	errCodeBusy           = 0x07
)

type tlvItem struct {
	typ   byte
	value []byte
}

// decodeTLV8 parses items, joining consecutive fragments of the same type.
// Duplicate non-adjacent types are rejected. The input is already bounded by
// the request body limit.
func decodeTLV8(b []byte) (map[byte][]byte, error) {
	out := map[byte][]byte{}
	last := -1
	for len(b) > 0 {
		if len(b) < 2 || len(b)-2 < int(b[1]) {
			return nil, errors.New("truncated TLV8 item")
		}
		typ, n := b[0], int(b[1])
		value := b[2 : 2+n]
		if int(typ) == last {
			out[typ] = append(out[typ], value...)
		} else {
			if _, dup := out[typ]; dup {
				return nil, fmt.Errorf("duplicate TLV8 type %d", typ)
			}
			out[typ] = append([]byte{}, value...)
		}
		last = int(typ)
		b = b[2+n:]
	}
	return out, nil
}

// encodeTLV8 writes items in order, fragmenting values over 255 bytes.
func encodeTLV8(items ...tlvItem) []byte {
	var out []byte
	for _, it := range items {
		v := it.value
		for {
			n := min(len(v), 255)
			out = append(out, it.typ, byte(n))
			out = append(out, v[:n]...)
			v = v[n:]
			if len(v) == 0 {
				break
			}
		}
	}
	return out
}

func tlvByte(typ, v byte) tlvItem { return tlvItem{typ, []byte{v}} }

func tlvErrorReply(state, code byte) []byte {
	return encodeTLV8(tlvByte(tlvState, state), tlvByte(tlvError, code))
}
