package httpapi

import (
	"context"
	"net/netip"
)

// ClientAddr returns the client address the handler put into ctx, and whether it put one there at all.
func ClientAddr(ctx context.Context) (netip.Addr, bool) {
	addr, ok := ctx.Value(clientAddrKey{}).(netip.Addr)

	return addr, ok
}

// LimitFiles makes limit the largest file that a handler built from o takes, so that a test need not send 500 MB.
func (o *Options) LimitFiles(limit int64) { o.maxFileBytes = limit }
