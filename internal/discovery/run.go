package discovery

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"time"
)

type RegisterFunc func(context.Context, Adapter, Service) (func() error, error)

// Run owns the listener and the AirPlay registration. No connection can start a session.
func Run(parent context.Context, a Adapter, records []Service, adapters func() ([]Adapter, error), register RegisterFunc, ready func()) (err error) {
	if len(records) != 1 || records[0].Type != airPlayType || records[0].Port == 0 {
		return errors.New("expected one AirPlay service with a nonzero TCP port")
	}
	service := records[0]
	if err := validateName(service.Instance); err != nil {
		return err
	}
	if len(service.TXT) == 0 {
		return errors.New("missing AirPlay TXT data")
	}
	check := func() error {
		all, e := adapters()
		if e != nil {
			return e
		}
		current, e := Select(all, a.Index, a.Profile == Public)
		if e != nil {
			return fmt.Errorf("selected network changed or unavailable: %w", e)
		}
		if current != a {
			return errors.New("selected network changed; restart FreeAir")
		}
		return nil
	}
	if err = check(); err != nil {
		return err
	}
	addr := netip.AddrPortFrom(a.IP, service.Port)
	listener, e := net.ListenTCP("tcp4", net.TCPAddrFromAddrPort(addr))
	if e != nil {
		return fmt.Errorf("bind %s (check --port and adapter): %w", addr, e)
	}
	return serve(parent, listener, a, service, check, register, ready)
}

func serve(parent context.Context, listener *net.TCPListener, a Adapter, service Service, check func() error, register RegisterFunc, ready func()) (err error) {
	ctx, stop := context.WithCancelCause(parent)
	var withdraw func() error
	defer func() {
		stop(nil)
		listener.Close()
		if withdraw != nil {
			err = errors.Join(err, withdraw())
		}
	}()
	go func() {
		for {
			c, e := listener.AcceptTCP()
			if e != nil {
				stop(e)
				return
			}
			c.Close()
		}
	}()
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if e := check(); e != nil {
					stop(e)
					return
				}
			}
		}
	}()
	if ctx.Err() == nil {
		request, cancel := context.WithTimeout(ctx, 10*time.Second)
		undo, e := register(request, a, service)
		cancel()
		if e != nil {
			if ctx.Err() == nil {
				return fmt.Errorf("register %s: %w", service.Type, e)
			}
			if e != context.Canceled {
				return errors.Join(context.Cause(ctx), fmt.Errorf("registration cleanup: %w", e))
			}
		} else {
			withdraw = undo
		}
	}
	if ctx.Err() == nil {
		if e := check(); e != nil {
			return e
		}
		if ctx.Err() == nil {
			ready()
		}
	}
	<-ctx.Done()
	if parent.Err() != nil {
		return nil
	}
	return context.Cause(ctx)
}
