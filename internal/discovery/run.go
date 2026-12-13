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

// Run owns the listener and both registrations. No connection can start a session.
func Run(parent context.Context, a Adapter, records []Service, adapters func() ([]Adapter, error), register RegisterFunc, ready func()) (err error) {
	if len(records) != 2 || records[0].Port == 0 || records[0].Port != records[1].Port {
		return errors.New("expected two services on one TCP port")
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
	addr := netip.AddrPortFrom(a.IP, records[0].Port)
	listener, e := net.ListenTCP("tcp4", net.TCPAddrFromAddrPort(addr))
	if e != nil {
		return fmt.Errorf("bind %s (check --port and adapter): %w", addr, e)
	}
	return serve(parent, listener, a, records, check, register, ready)
}

func serve(parent context.Context, listener *net.TCPListener, a Adapter, records []Service, check func() error, register RegisterFunc, ready func()) (err error) {
	ctx, stop := context.WithCancelCause(parent)
	var cleanups []func() error
	defer func() {
		stop(nil)
		listener.Close()
		for i := len(cleanups) - 1; i >= 0; i-- {
			err = errors.Join(err, cleanups[i]())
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
	for _, s := range records {
		if ctx.Err() != nil {
			break
		}
		request, cancel := context.WithTimeout(ctx, 10*time.Second)
		undo, e := register(request, a, s)
		cancel()
		if e != nil {
			if ctx.Err() != nil {
				if e != context.Canceled {
					return errors.Join(context.Cause(ctx), fmt.Errorf("registration cleanup: %w", e))
				}
				break
			}
			return fmt.Errorf("register %s: %w", s.Type, e)
		}
		cleanups = append(cleanups, undo)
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
