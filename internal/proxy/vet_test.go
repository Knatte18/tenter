// vet_test.go covers the judgement of the addresses the proxy may dial.

package proxy_test

import (
	"net/netip"
	"testing"

	"github.com/Knatte18/tenter/internal/proxy"
)

func TestVetAddressAcceptsGlobalUnicastAlone(t *testing.T) {
	t.Parallel()
	local := []netip.Prefix{netip.MustParsePrefix("93.184.216.10/24"), netip.MustParsePrefix("2a01:4f8::5/64")}
	tests := []struct {
		address string
		wantErr string
	}{
		{"93.184.217.1", ""},
		{"2606:4700::1", ""},
		{"::ffff:93.184.217.1", ""},
		{"64:ff9b::5db8:d901", ""},
		{"2002:5db8:d901::1", ""},
		{"0.1.2.3", "0.1.2.3 is not a global unicast address"},
		{"10.1.2.3", "10.1.2.3 is not a global unicast address"},
		{"100.64.0.1", "100.64.0.1 is not a global unicast address"},
		{"127.0.0.1", "127.0.0.1 is not a global unicast address"},
		{"169.254.169.254", "169.254.169.254 is not a global unicast address"},
		{"172.16.0.1", "172.16.0.1 is not a global unicast address"},
		{"192.0.2.1", "192.0.2.1 is not a global unicast address"},
		{"192.168.1.1", "192.168.1.1 is not a global unicast address"},
		{"198.18.0.1", "198.18.0.1 is not a global unicast address"},
		{"224.0.0.1", "224.0.0.1 is not a global unicast address"},
		{"240.0.0.1", "240.0.0.1 is not a global unicast address"},
		{"255.255.255.255", "255.255.255.255 is not a global unicast address"},
		{"::", ":: is not a global unicast address"},
		{"::1", "::1 is not a global unicast address"},
		{"fd00:ec2::254", "fd00:ec2::254 is not a global unicast address"},
		{"fe80::1%eth0", "fe80::1 is not a global unicast address"},
		{"ff02::1", "ff02::1 is not a global unicast address"},
		{"2001:db8::1", "2001:db8::1 is not a global unicast address"},
		{"64:ff9b::7f00:1", "64:ff9b::7f00:1 embeds 127.0.0.1, which is not a global unicast address"},
		{"93.184.216.10", "93.184.216.10 lies inside 93.184.216.10/24, a prefix of the machine's own interfaces"},
		{"2a01:4f8::77", "2a01:4f8::77 lies inside 2a01:4f8::5/64, a prefix of the machine's own interfaces"},
		{"64:ff9b::5db8:d84d", "64:ff9b::5db8:d84d lies inside 93.184.216.10/24, a prefix of the machine's own interfaces"},
	}
	for _, tt := range tests {
		t.Run(tt.address, func(t *testing.T) {
			t.Parallel()
			err := proxy.VetAddress(netip.MustParseAddr(tt.address), local)
			if got := errorText(err); got != tt.wantErr {
				t.Errorf("VetAddress(%s) = %q; want %q", tt.address, got, tt.wantErr)
			}
		})
	}
}

// errorText answers the text of err, or empty for no error.
func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
