package connectx

import (
	"net"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"connectrpc.com/otelconnect"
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

// ClientOptions returns the shared client options: gRPC wire protocol,
// tracing and request-id propagation.
func ClientOptions(extra ...connect.ClientOption) ([]connect.ClientOption, error) {
	otelIC, err := otelconnect.NewInterceptor()
	if err != nil {
		return nil, err
	}
	return append([]connect.ClientOption{
		connect.WithGRPC(),
		connect.WithInterceptors(otelIC, newRequestIDInterceptor()),
	}, extra...), nil
}
