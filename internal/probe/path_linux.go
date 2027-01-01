package probe

import (
	"context"
	"net/netip"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/hamwynp/nscli/internal/model"
)

// hopsTo asks every router on the way for its address. Packets with a short life die on the way,
// and whoever drops them says so. The kernel hands those notes to an ordinary UDP socket, so this
// needs no special rights.
func hopsTo(ctx context.Context, to netip.Addr, most int) []model.Hop {
	hops := make([]model.Hop, most)
	arrived := make([]bool, most)
	var wg sync.WaitGroup
	for i := range hops {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 2 {
				hops[i].N = i + 1
				ip, took, end := hop(to, i+1)
				if ip.IsValid() {
					hops[i].IP, hops[i].MS, arrived[i] = ip.String(), took, end
					return
				}
				if ctx.Err() != nil {
					return
				}
			}
		}()
	}
	wg.Wait()
	for i := range hops {
		if arrived[i] {
			return hops[:i+1]
		}
	}
	// it never got there: leave out the silence at the end
	for n := len(hops); n > 0; n-- {
		if hops[n-1].IP != "" {
			return hops[:n]
		}
	}
	return nil
}

func hop(to netip.Addr, ttl int) (from netip.Addr, took float64, arrived bool) {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return
	}
	defer unix.Close(fd)
	if unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_TTL, ttl) != nil || unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_RECVERR, 1) != nil {
		return
	}
	if unix.Connect(fd, &unix.SockaddrInet4{Port: 33434, Addr: to.As4()}) != nil {
		return
	}
	t := time.Now()
	if _, err := unix.Write(fd, make([]byte, 24)); err != nil {
		return
	}
	p := []unix.PollFd{{Fd: int32(fd)}} // errors are reported without asking
	for {
		left := 1500 - int(time.Since(t).Milliseconds())
		if left <= 0 {
			return
		}
		n, err := unix.Poll(p, left)
		if err == unix.EINTR {
			continue
		}
		if err != nil || n == 0 {
			return
		}
		break
	}
	took = ms(t)
	oob := make([]byte, 512)
	_, n, _, _, err := unix.Recvmsg(fd, make([]byte, 64), oob, unix.MSG_ERRQUEUE)
	if err != nil {
		return
	}
	list, err := syscall.ParseSocketControlMessage(oob[:n])
	if err != nil {
		return
	}
	for _, m := range list {
		// struct sock_extended_err is 16 bytes, the sender's sockaddr_in follows: family, port, address
		if m.Header.Level == unix.IPPROTO_IP && m.Header.Type == unix.IP_RECVERR && len(m.Data) >= 24 && m.Data[4] == unix.SO_EE_ORIGIN_ICMP {
			from = netip.AddrFrom4([4]byte(m.Data[20:24]))
			return from, took, m.Data[5] == 3 && from == to
		}
	}
	return
}
