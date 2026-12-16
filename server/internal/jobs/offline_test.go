package jobs

import (
	"net/netip"
	"testing"
)

func TestOfflineNetworks(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "10.0.0.5", "192.168.1.1", "172.16.0.1", "169.254.169.254", "100.100.100.200", "::1", "::ffff:127.0.0.1", "fd00::1", "fe80::1", "0.0.0.0"} {
		if publicIP(netip.MustParseAddr(ip)) {
			t.Error(ip)
		}
	}
	if !publicIP(netip.MustParseAddr("8.8.8.8")) {
		t.Fatal("public IP blocked")
	}
}
