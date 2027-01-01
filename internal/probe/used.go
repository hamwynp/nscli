package probe

import (
	"context"
	"net"
	"sync/atomic"
	"time"
)

// Used counts the bytes that went over the line in both directions for everything that is measured,
// without pings and the headers of packets.
var Used atomic.Int64

type counted struct{ net.Conn }

func (c counted) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	Used.Add(int64(n))
	return n, err
}

func (c counted) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	Used.Add(int64(n))
	return n, err
}

// open is the one way out: every connection is counted.
func open(ctx context.Context, network, addr string, within time.Duration) (net.Conn, error) {
	c, err := (&net.Dialer{Timeout: within}).DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	return counted{c}, nil
}

func openPlain(ctx context.Context, network, addr string) (net.Conn, error) {
	return open(ctx, network, addr, 30*time.Second)
}
