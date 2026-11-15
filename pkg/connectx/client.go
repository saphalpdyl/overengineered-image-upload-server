package connectx

import (
	"net"
	"net/http"
	"time"

	"connectrpc.com/connect"
)

// NewHTTPClient returns a client that speaks HTTP/2 with prior knowledge over
// cleartext (h2c), matching NewH2CServer.
func NewHTTPClient() *http.Client {
	var p http.Protocols
	p.SetUnencryptedHTTP2(true)
	return &http.Client{
		Transport: &http.Transport{
			Protocols:           &p,
			DialContext:         (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			MaxIdleConnsPerHost: 64,
			IdleConnTimeout:     90 * time.Second,
		},
	}
}

// ClientOptions returns the shared client options: gRPC wire protocol and
// request-id propagation (so one request can be followed across services in
// the logs).
func ClientOptions(extra ...connect.ClientOption) []connect.ClientOption {
	return append([]connect.ClientOption{
		connect.WithGRPC(),
		connect.WithInterceptors(newRequestIDInterceptor()),
	}, extra...)
}
