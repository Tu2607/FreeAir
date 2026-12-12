//go:build !windows

package discovery

import (
	"context"
	"errors"
)

var unsupported = errors.New("FreeAir requires Windows x86_64")

func Adapters() ([]Adapter, error)                                     { return nil, unsupported }
func Register(context.Context, Adapter, Service) (func() error, error) { return nil, unsupported }
