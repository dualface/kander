package config

import (
	"errors"
	"net"
	"testing"
)

func stubLocalHost(t *testing.T) {
	t.Helper()
	savedName, savedAddrs, savedLookup := localHostname, interfaceAddrs, lookupHost
	localHostname = func() (string, error) { return "center5900", nil }
	interfaceAddrs = func() ([]net.Addr, error) {
		return []net.Addr{&net.IPNet{IP: net.ParseIP("192.168.7.20"), Mask: net.CIDRMask(24, 32)}}, nil
	}
	lookupHost = func(host string) ([]string, error) {
		switch host {
		case "self.example":
			return []string{"192.168.7.20"}, nil
		case "lab5900":
			return []string{"192.168.7.31"}, nil
		}
		return nil, errors.New("no such host")
	}
	t.Cleanup(func() { localHostname, interfaceAddrs, lookupHost = savedName, savedAddrs, savedLookup })
}

func TestServerOnThisHostAcceptsLocalAddresses(t *testing.T) {
	stubLocalHost(t)
	for _, raw := range []string{
		"http://127.0.0.1:7878", "http://[::1]:7878", "http://localhost:7878",
		"http://center5900:7878", "http://192.168.7.20:7878", "https://self.example",
	} {
		if !ServerOnThisHost(raw) {
			t.Errorf("ServerOnThisHost(%q) = false, want true", raw)
		}
	}
}

func TestServerOnThisHostRejectsRemoteAddresses(t *testing.T) {
	stubLocalHost(t)
	for _, raw := range []string{"http://lab5900:7878", "http://192.168.7.31:7878", "http://unknown.example", "not a url"} {
		if ServerOnThisHost(raw) {
			t.Errorf("ServerOnThisHost(%q) = true, want false", raw)
		}
	}
}
