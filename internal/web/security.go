package web

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/dualface/kander/v2/internal/command"
)

const (
	sessionCookiePrefix = "kander_web_session_"
	csrfHeader          = "X-Kander-CSRF"
	maxRequestBody      = 1 << 20
	contentPolicy       = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
)

func ParseListen(raw string) (string, error) {
	host, portText, err := net.SplitHostPort(raw)
	if err != nil {
		return "", command.Usage("web.srv_listen_invalid", raw)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 0 || port > 65535 || portText != strconv.Itoa(port) {
		return "", command.Usage("web.srv_listen_invalid", raw)
	}
	if host == "" {
		return net.JoinHostPort("", portText), nil
	}
	if strings.EqualFold(host, "localhost") {
		return net.JoinHostPort("127.0.0.1", portText), nil
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.Zone() != "" {
			return "", command.Usage("web.srv_listen_invalid", raw)
		}
		return net.JoinHostPort(addr.Unmap().String(), portText), nil
	}
	if !validHostName(host) {
		return "", command.Usage("web.srv_listen_invalid", raw)
	}
	return net.JoinHostPort(strings.ToLower(host), portText), nil
}

func ParseAllowHost(raw string) (string, error) {
	if addr, err := netip.ParseAddr(raw); err == nil {
		if addr.Zone() != "" {
			return "", command.Usage("web.srv_allow_host_invalid", raw)
		}
		return addr.Unmap().String(), nil
	}
	if !validHostName(raw) {
		return "", command.Usage("web.srv_allow_host_invalid", raw)
	}
	return strings.ToLower(raw), nil
}

func listenName(address string) string {
	host, _, err := net.SplitHostPort(address)
	if err != nil || host == "" {
		return ""
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return ""
	}
	return host
}

func validHostName(name string) bool {
	name = strings.TrimSuffix(name, ".")
	if name == "" || len(name) > 253 {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}

func hasPort(host string) bool {
	_, _, err := net.SplitHostPort(host)
	return err == nil
}

type hostPolicy struct {
	port  string
	exact map[string]bool
	anyIP bool
}

func allowedHosts(bound netip.AddrPort, names []string) hostPolicy {
	port := strconv.Itoa(int(bound.Port()))
	policy := hostPolicy{port: port, exact: map[string]bool{}}
	add := func(host string) { policy.exact[strings.ToLower(net.JoinHostPort(host, port))] = true }
	addr := bound.Addr().Unmap()
	switch {
	case addr == netip.MustParseAddr("127.0.0.1"):
		add("127.0.0.1")
		add("localhost")
		add("::1")
	case addr == netip.IPv6Loopback():
		add("::1")
		add("localhost")
	case addr.IsUnspecified():
		policy.anyIP = true
		add("localhost")
	default:
		add(addr.String())
	}
	for _, name := range names {
		add(name)
	}
	return policy
}

func (p hostPolicy) allows(host string) bool {
	host = strings.ToLower(host)
	if p.port == "80" && host != "" && !hasPort(host) {
		name := host
		if strings.HasPrefix(name, "[") && strings.HasSuffix(name, "]") {
			name = name[1 : len(name)-1]
			if !strings.Contains(name, ":") || strings.ContainsAny(name, "[]") {
				return false
			}
		} else if strings.ContainsAny(name, "[]:") {
			return false
		}
		host = net.JoinHostPort(name, p.port)
	}
	if p.exact[host] {
		return true
	}
	if !p.anyIP {
		return false
	}
	name, port, err := net.SplitHostPort(host)
	if err != nil || port != p.port {
		return false
	}
	addr, err := netip.ParseAddr(name)
	return err == nil && addr.Zone() == "" && net.JoinHostPort(addr.String(), port) == host
}

type guard struct {
	hosts        hostPolicy
	cookieName   string
	launchToken  string
	sessionValue string
	csrfToken    string
	consumed     atomic.Bool
	next         http.Handler
}

func newGuard(bound netip.AddrPort, names []string, next http.Handler) (*guard, error) {
	launch, err := randomToken()
	if err != nil {
		return nil, err
	}
	session, err := randomToken()
	if err != nil {
		return nil, err
	}
	csrf, err := randomToken()
	if err != nil {
		return nil, err
	}
	cookieName := sessionCookiePrefix + strconv.Itoa(int(bound.Port()))
	if bound.Port() == 0 {
		suffix, err := randomToken()
		if err != nil {
			return nil, err
		}
		cookieName = sessionCookiePrefix + suffix[:16]
	}
	return &guard{hosts: allowedHosts(bound, names), cookieName: cookieName, launchToken: launch, sessionValue: session, csrfToken: csrf, next: next}, nil
}

func randomToken() (string, error) {
	buffer := make([]byte, 32)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}

func equalSecret(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (g *guard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	header := w.Header()
	header.Set("Content-Security-Policy", contentPolicy)
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Cache-Control", "no-store")
	header.Set("Referrer-Policy", "no-referrer")
	if !g.hosts.allows(r.Host) {
		http.Error(w, "forbidden host", http.StatusForbidden)
		return
	}
	if r.URL.Path == "/" && r.Method == http.MethodGet && r.URL.Query().Has("token") {
		g.handshake(w, r)
		return
	}
	if !g.authenticated(r) {
		g.unauthorized(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if status, code, message := g.checkWrite(r); status != 0 {
			writeJSONError(w, status, code, message)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
	}
	g.next.ServeHTTP(w, r)
}

func (g *guard) handshake(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if !equalSecret(token, g.launchToken) || !g.consumed.CompareAndSwap(false, true) {
		http.Error(w, "invalid or used launch token", http.StatusUnauthorized)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: g.cookieName, Value: g.sessionValue, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (g *guard) authenticated(r *http.Request) bool {
	cookie, err := r.Cookie(g.cookieName)
	return err == nil && equalSecret(cookie.Value, g.sessionValue)
}

func (g *guard) unauthorized(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized", "session required")
		return
	}
	http.Error(w, "kander web: open the launch URL printed by the kander web command to start a session", http.StatusUnauthorized)
}

func (g *guard) checkWrite(r *http.Request) (int, string, string) {
	origin := r.Header.Get("Origin")
	site := r.Header.Get("Sec-Fetch-Site")
	if origin == "" && site == "" {
		return http.StatusForbidden, "forbidden_origin", "same-origin request required"
	}
	if origin != "" && !strings.EqualFold(origin, "http://"+r.Host) {
		return http.StatusForbidden, "forbidden_origin", "cross-origin request refused"
	}
	if site != "" && site != "same-origin" {
		return http.StatusForbidden, "forbidden_origin", "cross-site request refused"
	}
	if !equalSecret(r.Header.Get(csrfHeader), g.csrfToken) {
		return http.StatusForbidden, "csrf", "missing or invalid CSRF token"
	}
	mediaType := strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0])
	if !strings.EqualFold(mediaType, "application/json") {
		return http.StatusUnsupportedMediaType, "unsupported_media_type", "application/json required"
	}
	return 0, "", ""
}
