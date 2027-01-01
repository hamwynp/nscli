//go:build !linux

package probe

import (
	"context"
	"net/netip"

	"github.com/hamwynp/nscli/internal/model"
)

// hopsTo needs a feature of Linux sockets. Elsewhere the way isn't followed.
func hopsTo(context.Context, netip.Addr, int) []model.Hop { return nil }
