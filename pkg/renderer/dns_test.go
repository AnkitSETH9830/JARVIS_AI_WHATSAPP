package renderer

import (
	"context"
	"net"
	"os"
	"testing"
	"time"
)

// The renderer tests hit latex.codecogs.com. In the proot test environment
// /etc/resolv.conf points at [::1], so the pure-Go resolver fails before any
// request leaves the device. main.go pins the resolver the same way at boot.
func TestMain(m *testing.M) {
	if _, err := os.Stat("/etc/resolv.conf"); err != nil {
		net.DefaultResolver = &net.Resolver{
			PreferGo: true,
			Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
				d := net.Dialer{Timeout: 5 * time.Second}
				return d.DialContext(ctx, "udp", "8.8.8.8:53")
			},
		}
	}
	os.Exit(m.Run())
}
