package mobilebridge

import (
	"testing"
)

func TestEndpointsListsEveryLANAddress(t *testing.T) {
	// A machine on both Wi-Fi and Ethernet has two reachable LAN addresses.
	// The phone races them, so both must be advertised — the old AutopickLANIP
	// kept only the first, so the phone could never try the other.
	got := Endpoints(EndpointInputs{
		LANHosts: []string{"192.168.1.42", "10.0.0.5"},
		Port:     3011,
	})

	want := []Endpoint{
		{Kind: KindLAN, Host: "192.168.1.42", Port: 3011, Secure: false},
		{Kind: KindLAN, Host: "10.0.0.5", Port: 3011, Secure: false},
	}
	assertEndpoints(t, got, want)
}

func assertEndpoints(t *testing.T, got, want []Endpoint) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d endpoints %v, want %d %v", len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("endpoint %d: got %+v want %+v", i, got[i], want[i])
		}
	}
}

func TestEndpointsPutsTailscaleAfterLAN(t *testing.T) {
	// A client that cannot race should try LAN before Tailscale.
	got := Endpoints(EndpointInputs{
		LANHosts:       []string{"192.168.1.42"},
		TailscaleHosts: []string{"100.72.46.7"},
		Port:           3011,
	})

	want := []Endpoint{
		{Kind: KindLAN, Host: "192.168.1.42", Port: 3011, Secure: false},
		{Kind: KindTailscale, Host: "100.72.46.7", Port: 3011, Secure: false},
	}
	assertEndpoints(t, got, want)
}

func TestEndpointsIsEmptyWhenNothingIsReachable(t *testing.T) {
	// No network is a real state, not an error. The phone must
	// receive an empty list and say "offline" rather than race a stale address.
	got := Endpoints(EndpointInputs{Port: 3011})
	assertEndpoints(t, got, nil)
}
