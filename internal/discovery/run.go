package discovery

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sync"
	"time"
)

type RegisterFunc func(context.Context, Adapter, Service) (func() error, error)

// Handler serves one accepted connection. It must close the connection when done.
// Run closes the connection on shutdown, which unblocks any pending read.
type Handler func(net.Conn)

// maxConnections bounds concurrently handled connections. Others close at once.
const maxConnections = 4

// Run owns the listener and the AirPlay registration. A nil handler closes
// each connection immediately.
func Run(parent context.Context, a Adapter, records []Service, adapters func() ([]Adapter, error), register RegisterFunc, handle Handler, ready func()) (err error) {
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
	return serve(parent, listener, a, service, check, register, handle, ready)
}

func serve(parent context.Context, listener *net.TCPListener, a Adapter, service Service, check func() error, register RegisterFunc, handle Handler, ready func()) (err error) {
	ctx, stop := context.WithCancelCause(parent)
	var withdraw func() error
	var conns sync.WaitGroup
	defer func() {
		stop(nil)
		listener.Close()
		conns.Wait()
		if withdraw != nil {
			err = errors.Join(err, withdraw())
		}
	}()
	slots := make(chan struct{}, maxConnections)
	conns.Go(func() {
		for {
			c, e := listener.AcceptTCP()
			if e != nil {
				stop(e)
				return
			}
			if handle == nil {
				c.Close()
				continue
			}
			select {
			case slots <- struct{}{}:
			default:
				c.Close()
				continue
			}
			done := make(chan struct{})
			conns.Go(func() {
				defer func() { <-slots }()
				defer close(done)
				handle(c)
			})
			conns.Go(func() {
				select {
				case <-ctx.Done():
					c.Close()
				case <-done:
				}
			})
		}
	})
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
