package mobilebridge

// EndpointKind names a way to reach this daemon. The phone races every
// advertised endpoint and prefers the lowest-latency kind that answers.
type EndpointKind string

// Endpoint kinds prefer direct LAN addresses before Tailscale addresses.
const (
	KindLAN       EndpointKind = "lan"
	KindTailscale EndpointKind = "tailscale"
)

// Endpoint is one advertised route to the daemon.
type Endpoint struct {
	Kind   EndpointKind `json:"kind"`
	Host   string       `json:"host"`
	Port   int          `json:"port"`
	Secure bool         `json:"secure"`
}

// EndpointInputs is everything Endpoints needs to build the candidate list.
type EndpointInputs struct {
	LANHosts       []string
	TailscaleHosts []string
	Port           int
}

// Endpoints builds the candidate list the phone races.
//
// A zero port means the LAN listener is not bound — Connect Mobile is off, or
// still starting — so there is nothing to advertise at all. Emitting host:0
// entries would have the phone race addresses that cannot work.
func Endpoints(in EndpointInputs) []Endpoint {
	var out []Endpoint
	if in.Port <= 0 {
		return nil
	}
	for _, h := range in.LANHosts {
		out = append(out, Endpoint{Kind: KindLAN, Host: h, Port: in.Port})
	}
	for _, h := range in.TailscaleHosts {
		out = append(out, Endpoint{Kind: KindTailscale, Host: h, Port: in.Port})
	}
	return out
}
