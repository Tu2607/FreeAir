package proto

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"
)

const MaxControlBytes = 64 << 10

type Hello struct {
	Codec       string `json:"codec"`
	Chroma      string `json:"chroma"`
	Width       uint32 `json:"width"`
	Height      uint32 `json:"height"`
	FPS         uint32 `json:"fps"`
	BitrateMbps uint32 `json:"bitrate_mbps"`
}
type SessionConfig struct {
	ConfigID   uint32 `json:"config_id"`
	Width      uint32 `json:"width"`
	Height     uint32 `json:"height"`
	FPS        uint32 `json:"fps"`
	Codec      string `json:"codec"`
	Chroma     string `json:"chroma"`
	BitDepth   uint8  `json:"bit_depth"`
	ColorSpace string `json:"color_space"`
	FullRange  bool   `json:"full_range"`
}
type RequestIDR struct {
	LastCompleteFrameID uint64 `json:"last_complete_frame_id"`
	Reason              string `json:"reason"`
}
type Status struct {
	LastDecodedFrame   *uint64 `json:"last_decoded_frame"`
	LastPresentedFrame *uint64 `json:"last_presented_frame"`
	QueueDepth         uint32  `json:"queue_depth"`
	DroppedFrames      uint64  `json:"dropped_frames"`
}

func WriteControl(w io.Writer, msg any) error {
	t, plain, err := normalizeControl(msg)
	if err != nil {
		return err
	}
	if err = validateControl(plain); err != nil {
		return err
	}
	var body []byte
	switch m := plain.(type) {
	case Hello:
		body, err = json.Marshal(struct {
			Type string `json:"type"`
			Hello
		}{t, m})
	case SessionConfig:
		body, err = json.Marshal(struct {
			Type string `json:"type"`
			SessionConfig
		}{t, m})
	case RequestIDR:
		body, err = json.Marshal(struct {
			Type string `json:"type"`
			RequestIDR
		}{t, m})
	case Status:
		body, err = json.Marshal(struct {
			Type string `json:"type"`
			Status
		}{t, m})
	}
	if err != nil {
		return err
	}
	if len(body) == 0 || len(body) > MaxControlBytes {
		return fmt.Errorf("control message size %d exceeds limit", len(body))
	}
	var h [4]byte
	binary.BigEndian.PutUint32(h[:], uint32(len(body)))
	if err = writeAll(w, h[:]); err != nil {
		return err
	}
	return writeAll(w, body)
}

func normalizeControl(msg any) (string, any, error) {
	switch m := msg.(type) {
	case Hello:
		return "HELLO", m, nil
	case *Hello:
		if m != nil {
			return "HELLO", *m, nil
		}
	case SessionConfig:
		return "SESSION_CONFIG", m, nil
	case *SessionConfig:
		if m != nil {
			return "SESSION_CONFIG", *m, nil
		}
	case RequestIDR:
		return "REQUEST_IDR", m, nil
	case *RequestIDR:
		if m != nil {
			return "REQUEST_IDR", *m, nil
		}
	case Status:
		return "STATUS", m, nil
	case *Status:
		if m != nil {
			return "STATUS", *m, nil
		}
	default:
		return "", nil, fmt.Errorf("unsupported control message %T", msg)
	}
	return "", nil, errors.New("nil control message")
}

func ReadControl(r io.Reader) (any, error) {
	var h [4]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(h[:])
	if n == 0 || n > MaxControlBytes {
		return nil, fmt.Errorf("invalid control message size %d", n)
	}
	b := make([]byte, int(n))
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, err
	}
	if !utf8.Valid(b) {
		return nil, errors.New("control message is not valid UTF-8")
	}
	if err := rejectDuplicateKeys(b); err != nil {
		return nil, err
	}
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(b, &head); err != nil {
		return nil, err
	}
	switch head.Type {
	case "HELLO":
		var wire struct {
			Type string `json:"type"`
			Hello
		}
		if err := decodeStrict(b, &wire); err != nil {
			return nil, err
		}
		if err := requireFields(b, "type", "codec", "chroma", "width", "height", "fps", "bitrate_mbps"); err != nil {
			return nil, err
		}
		if err := validateControl(wire.Hello); err != nil {
			return nil, err
		}
		return wire.Hello, nil
	case "SESSION_CONFIG":
		var wire struct {
			Type string `json:"type"`
			SessionConfig
		}
		if err := decodeStrict(b, &wire); err != nil {
			return nil, err
		}
		if err := requireFields(b, "type", "config_id", "width", "height", "fps", "codec", "chroma", "bit_depth", "color_space", "full_range"); err != nil {
			return nil, err
		}
		if err := validateControl(wire.SessionConfig); err != nil {
			return nil, err
		}
		return wire.SessionConfig, nil
	case "REQUEST_IDR":
		var wire struct {
			Type string `json:"type"`
			RequestIDR
		}
		if err := decodeStrict(b, &wire); err != nil {
			return nil, err
		}
		if err := requireFields(b, "type", "last_complete_frame_id", "reason"); err != nil {
			return nil, err
		}
		if err := validateControl(wire.RequestIDR); err != nil {
			return nil, err
		}
		return wire.RequestIDR, nil
	case "STATUS":
		var wire struct {
			Type string `json:"type"`
			Status
		}
		if err := decodeStrict(b, &wire); err != nil {
			return nil, err
		}
		if err := requireFields(b, "type", "last_decoded_frame", "last_presented_frame", "queue_depth", "dropped_frames"); err != nil {
			return nil, err
		}
		if err := rejectNulls(b, "queue_depth", "dropped_frames"); err != nil {
			return nil, err
		}
		if err := validateControl(wire.Status); err != nil {
			return nil, err
		}
		return wire.Status, nil
	default:
		return nil, fmt.Errorf("unknown control message type %q", head.Type)
	}
}

func decodeStrict(data []byte, dst any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("multiple control JSON values")
		}
		return err
	}
	return nil
}
func requireFields(data []byte, keys ...string) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for _, k := range keys {
		if _, ok := fields[k]; !ok {
			return fmt.Errorf("missing control field %q", k)
		}
		if bytes.Equal(bytes.TrimSpace(fields[k]), []byte("null")) {
			if k != "last_decoded_frame" && k != "last_presented_frame" {
				return fmt.Errorf("null control field %q", k)
			}
		}
	}
	return nil
}
func rejectNulls(data []byte, keys ...string) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for _, k := range keys {
		if bytes.Equal(bytes.TrimSpace(fields[k]), []byte("null")) {
			return fmt.Errorf("null control field %q", k)
		}
	}
	return nil
}
func rejectDuplicateKeys(data []byte) error {
	d := json.NewDecoder(bytes.NewReader(data))
	if err := walkJSONValue(d); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		if err == nil {
			return errors.New("multiple control JSON values")
		}
		return err
	}
	return nil
}
func walkJSONValue(d *json.Decoder) error {
	tok, err := d.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]struct{}{}
		for d.More() {
			keyTok, err := d.Token()
			if err != nil {
				return err
			}
			key, ok := keyTok.(string)
			if !ok {
				return errors.New("invalid JSON object key")
			}
			if _, exists := seen[key]; exists {
				return fmt.Errorf("duplicate control JSON key %q", key)
			}
			seen[key] = struct{}{}
			if err := walkJSONValue(d); err != nil {
				return err
			}
		}
		_, err = d.Token()
		return err
	case '[':
		for d.More() {
			if err := walkJSONValue(d); err != nil {
				return err
			}
		}
		_, err = d.Token()
		return err
	default:
		return errors.New("invalid JSON delimiter")
	}
}

func validateControl(msg any) error {
	switch m := msg.(type) {
	case Hello:
		if m.Codec != "hevc" || m.Chroma != "420-10bit" || m.FPS == 0 || m.BitrateMbps == 0 || (m.Width == 0) != (m.Height == 0) || m.Width > 2560 || m.Height > 1440 {
			return errors.New("invalid HELLO fields; require HEVC Main10 420-10bit")
		}
	case SessionConfig:
		if m.ConfigID == 0 || m.Width == 0 || m.Height == 0 || m.Width > 2560 || m.Height > 1440 || m.FPS == 0 || m.Codec != "hevc" || m.Chroma != "420-10bit" || m.BitDepth != 10 || m.ColorSpace == "" {
			return errors.New("invalid SESSION_CONFIG fields; require HEVC Main10 420-10bit")
		}
	case RequestIDR:
		if m.Reason == "" || len(m.Reason) > 256 {
			return errors.New("invalid REQUEST_IDR fields")
		}
	case Status:
		if m.QueueDepth > 1<<20 {
			return errors.New("invalid STATUS queue depth")
		}
	default:
		return fmt.Errorf("unsupported control message %T", msg)
	}
	return nil
}
