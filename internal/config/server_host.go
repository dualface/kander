package config

import (
	"net"
	"net/url"
	"os"
	"strings"
)

// Seams of ServerOnThisHost: tests decide the host name and the interface addresses.
var (
	localHostname  = os.Hostname
	interfaceAddrs = net.InterfaceAddrs
	lookupHost     = net.LookupHost
)

// ServerOnThisHost reports whether rawURL names a server on this host: its host is a loopback
// address, localhost, the name of this host, or a name or address that resolves to an address of
// one of this host's interfaces. It only chooses the server mode of the install steps and the
// default of the install wizard; the server self-start keeps accepting loopback addresses only
// (servicectl.Local).
func ServerOnThisHost(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsUnspecified() || localAddress(ip)
	}
	if name, err := localHostname(); err == nil {
		name = strings.ToLower(name)
		if host == name || strings.HasPrefix(name, host+".") || strings.HasPrefix(host, name+".") {
			return true
		}
	}
	addrs, err := lookupHost(host)
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		if ip := net.ParseIP(addr); ip != nil && (ip.IsLoopback() || localAddress(ip)) {
			return true
		}
	}
	return false
}

// localAddress reports whether ip is assigned to an interface of this host.
func localAddress(ip net.IP) bool {
	addrs, err := interfaceAddrs()
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		if network, ok := addr.(*net.IPNet); ok && network.IP.Equal(ip) {
			return true
		}
	}
	return false
}
