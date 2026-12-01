package client

import "net/http"

// ProxyConfigured reports whether the effective transport uses a proxy for this server.
// Opaque transports cannot prove a direct route and return true. It performs no request.
func (c *Client) ProxyConfigured() (bool, error) {
	transport := c.http.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	direct, ok := transport.(*http.Transport)
	if !ok {
		return true, nil
	}
	if direct.Proxy == nil {
		return false, nil
	}
	proxy, err := direct.Proxy(&http.Request{URL: c.base})
	return proxy != nil, err
}
