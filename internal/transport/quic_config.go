// Package transport implements FreeAir's authenticated, single-viewer QUIC sessions.
package transport

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"syscall"
	"time"

	"github.com/quic-go/quic-go"
)

const pairWindow = 60 * time.Second

// Buffers are the kernel-reported sizes. A platform may cap either request.
type Buffers struct{ Read, Write int }

type socket struct {
	udp       *net.UDPConn
	transport *quic.Transport
	buffers   Buffers
}

func (s *socket) close() {
	_ = s.transport.Close()
	_ = s.udp.Close()
}

func privateEndpoint(addr netip.AddrPort) error {
	ip := addr.Addr()
	if !ip.IsPrivate() || ip.Is4In6() || ip.Zone() != "" || addr.Port() == 0 {
		return errors.New("explicit private IP address and nonzero UDP port required")
	}
	return nil
}

func openSocket(local netip.AddrPort) (*socket, error) {
	network := "udp4"
	if local.Addr().Is6() {
		network = "udp6"
	}
	udp, err := net.ListenUDP(network, net.UDPAddrFromAddrPort(local))
	if err != nil {
		return nil, err
	}
	// Keep the selected endpoint even when the kernel caps the requested buffers.
	_ = udp.SetReadBuffer(8 << 20)
	_ = udp.SetWriteBuffer(8 << 20)
	raw, err := udp.SyscallConn()
	if err != nil {
		udp.Close()
		return nil, err
	}
	var b Buffers
	var readErr, writeErr error
	err = raw.Control(func(fd uintptr) {
		b.Read, readErr = socketOption(fd, syscall.SO_RCVBUF)
		b.Write, writeErr = socketOption(fd, syscall.SO_SNDBUF)
	})
	if err = errors.Join(err, readErr, writeErr); err != nil {
		udp.Close()
		return nil, fmt.Errorf("inspect UDP buffers: %w", err)
	}
	return &socket{udp, &quic.Transport{Conn: udp}, b}, nil
}

func quicConfig(server, pair bool) *quic.Config {
	cfg := &quic.Config{
		MaxIdleTimeout: 6 * time.Second, KeepAlivePeriod: 2 * time.Second,
		MaxIncomingStreams: -1, MaxIncomingUniStreams: -1,
		InitialStreamReceiveWindow: 8 << 20, MaxStreamReceiveWindow: 8 << 20,
		InitialConnectionReceiveWindow: 24 << 20, MaxConnectionReceiveWindow: 24 << 20,
		RequireStreamCreditRelease: true,
	}
	if !pair {
		if server {
			cfg.MaxIncomingStreams = 1
		} else {
			cfg.MaxIncomingUniStreams = 2
		}
	}
	return cfg
}

func (d *Device) listen(s *socket, pair bool, cfg *quic.Config) (*quic.Listener, error) {
	tlsCfg, err := d.tlsConfig(true, pair)
	if err != nil {
		return nil, err
	}
	return s.transport.Listen(tlsCfg, cfg)
}

func (d *Device) dial(ctx context.Context, s *socket, addr netip.AddrPort, pair bool, cfg *quic.Config) (*quic.Conn, error) {
	tlsCfg, err := d.tlsConfig(false, pair)
	if err != nil {
		return nil, err
	}
	return s.transport.Dial(ctx, net.UDPAddrFromAddrPort(addr), tlsCfg, cfg)
}

func clientSocket(addr netip.AddrPort) (*socket, error) {
	if err := privateEndpoint(addr); err != nil {
		return nil, err
	}
	ip := netip.IPv4Unspecified()
	if addr.Addr().Is6() {
		ip = netip.IPv6Unspecified()
	}
	return openSocket(netip.AddrPortFrom(ip, 0))
}

// PairHost opens a single local approval window. Success records only the local pin.
func (d *Device) PairHost(ctx context.Context, addr netip.AddrPort, prompt Prompt) error {
	if err := privateEndpoint(addr); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, pairWindow)
	defer cancel()
	s, err := openSocket(addr)
	if err != nil {
		return err
	}
	defer s.close()
	l, err := d.listen(s, true, quicConfig(true, true))
	if err != nil {
		return err
	}
	defer l.Close()
	return d.pairAccept(ctx, l, prompt)
}

func (d *Device) pairAccept(ctx context.Context, l *quic.Listener, prompt Prompt) error {
	conn, err := l.Accept(ctx)
	if err != nil {
		return err
	}
	defer conn.CloseWithError(0, "enrollment finished")
	return d.approve(ctx, conn, prompt)
}

// PairClient never opens application streams. Reconnect separately to stream.
func (d *Device) PairClient(ctx context.Context, addr netip.AddrPort, prompt Prompt) error {
	ctx, cancel := context.WithTimeout(ctx, pairWindow)
	defer cancel()
	s, err := clientSocket(addr)
	if err != nil {
		return err
	}
	defer s.close()
	return d.pairDial(ctx, s, addr, prompt)
}

func (d *Device) pairDial(ctx context.Context, s *socket, addr netip.AddrPort, prompt Prompt) error {
	conn, err := d.dial(ctx, s, addr, true, quicConfig(false, true))
	if err != nil {
		return err
	}
	defer conn.CloseWithError(0, "enrollment finished")
	return d.approve(ctx, conn, prompt)
}
