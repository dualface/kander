package web

import (
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"
)

func decodeJSON(response *http.Response, into any) error {
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, into)
}

func TestParseListen(t *testing.T) {
	valid := map[string]string{
		"127.0.0.1:0":            "127.0.0.1:0",
		"127.0.0.1:8080":         "127.0.0.1:8080",
		"localhost:9000":         "127.0.0.1:9000",
		"LOCALHOST:9000":         "127.0.0.1:9000",
		"[::1]:7000":             "[::1]:7000",
		"127.0.0.2:81":           "127.0.0.2:81",
		"0.0.0.0:8080":           "0.0.0.0:8080",
		"[::]:8080":              "[::]:8080",
		":8080":                  ":8080",
		"192.168.1.10:80":        "192.168.1.10:80",
		"100.64.0.7:7881":        "100.64.0.7:7881",
		"[::ffff:10.0.0.1]:80":   "10.0.0.1:80",
		"Box.Example.ts.net:80":  "box.example.ts.net:80",
		"myhost:0":               "myhost:0",
		"box.example.ts.net.:80": "box.example.ts.net.:80",
	}
	for raw, want := range valid {
		got, err := ParseListen(raw)
		if err != nil || got != want {
			t.Errorf("ParseListen(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{"", "8080", "127.0.0.1", "127.0.0.1:99999", "127.0.0.1:-1", "127.0.0.1:abc", "[fe80::1%eth0]:80", "127.0.0.1:080", "0.0.0.0:", "bad_host:80", "-host:80", "a..b:80", "host name:80", ".:80", "a..:80"} {
		if got, err := ParseListen(raw); err == nil {
			t.Errorf("ParseListen(%q) accepted as %q", raw, got)
		}
	}
}

func TestParseAllowHost(t *testing.T) {
	valid := map[string]string{
		"Box.Example.ts.net":  "box.example.ts.net",
		"myhost":              "myhost",
		"192.168.1.10":        "192.168.1.10",
		"::FFFF:10.0.0.1":     "10.0.0.1",
		"2001:DB8::1":         "2001:db8::1",
		"Box.Example.ts.net.": "box.example.ts.net.",
	}
	for raw, want := range valid {
		got, err := ParseAllowHost(raw)
		if err != nil || got != want {
			t.Errorf("ParseAllowHost(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{"", "host:80", "[::1]", "fe80::1%eth0", "bad_host", "-host", "a..b", "http://host"} {
		if got, err := ParseAllowHost(raw); err == nil {
			t.Errorf("ParseAllowHost(%q) accepted as %q", raw, got)
		}
	}
}

func TestAllowedHostsFollowBoundAddress(t *testing.T) {
	cases := map[string][]string{
		"127.0.0.1:5000":    {"127.0.0.1:5000", "localhost:5000", "[::1]:5000"},
		"[::1]:5000":        {"[::1]:5000", "localhost:5000"},
		"127.0.0.2:5000":    {"127.0.0.2:5000"},
		"192.168.1.10:5000": {"192.168.1.10:5000"},
	}
	for bound, want := range cases {
		hosts := allowedHosts(netip.MustParseAddrPort(bound), nil)
		if len(hosts.exact) != len(want) || hosts.anyIP {
			t.Errorf("%s hosts = %+v, want %v", bound, hosts, want)
		}
		for _, host := range want {
			if !hosts.allows(host) {
				t.Errorf("%s does not allow %s", bound, host)
			}
		}
		for _, host := range []string{"127.0.0.1:5001", "evil.example:5000", "10.0.0.1:5000"} {
			if hosts.allows(host) {
				t.Errorf("%s allows the foreign host %s", bound, host)
			}
		}
	}
}

func TestAllowedHostsOfUnspecifiedAddressAcceptOnlyIPLiterals(t *testing.T) {
	for _, bound := range []string{"0.0.0.0:5000", "[::]:5000"} {
		hosts := allowedHosts(netip.MustParseAddrPort(bound), []string{"box.example.ts.net"})
		for _, host := range []string{"192.168.1.10:5000", "100.64.0.7:5000", "127.0.0.1:5000", "[::1]:5000", "[2001:DB8::1]:5000", "localhost:5000", "LOCALHOST:5000", "Box.Example.ts.net:5000"} {
			if !hosts.allows(host) {
				t.Errorf("%s does not allow %s", bound, host)
			}
		}
		for _, host := range []string{"evil.example:5000", "192.168.1.10:5001", "192.168.1.10", "localhost", "[fe80::1%25eth0]:5000", "box.example.ts.net:5001", "1.2.3.4.evil.example:5000", "0x7f.1:5000", ""} {
			if hosts.allows(host) {
				t.Errorf("%s allows %q", bound, host)
			}
		}
	}
}

func TestAllowedHostsAddNamedHosts(t *testing.T) {
	hosts := allowedHosts(netip.MustParseAddrPort("192.168.1.10:5000"), []string{"box.example.ts.net", "10.1.2.3", "2001:db8::1"})
	for _, host := range []string{"192.168.1.10:5000", "box.example.ts.net:5000", "10.1.2.3:5000", "[2001:db8::1]:5000"} {
		if !hosts.allows(host) {
			t.Errorf("named hosts do not allow %s", host)
		}
	}
	for _, host := range []string{"localhost:5000", "127.0.0.1:5000", "box.example.ts.net:5001", "other.example.ts.net:5000"} {
		if hosts.allows(host) {
			t.Errorf("named hosts allow %s", host)
		}
	}
}

func TestAllowedHostsOnPort80AcceptTheOmittedDefaultPort(t *testing.T) {
	cases := map[string][]string{
		"127.0.0.1:80":    {"127.0.0.1", "localhost", "[::1]", "127.0.0.1:80"},
		"192.168.1.10:80": {"192.168.1.10", "box.example.ts.net", "box.example.ts.net:80"},
		"0.0.0.0:80":      {"192.168.1.10", "[2001:db8::1]", "localhost", "box.example.ts.net", "10.0.0.1:80"},
	}
	for bound, want := range cases {
		hosts := allowedHosts(netip.MustParseAddrPort(bound), []string{"box.example.ts.net"})
		for _, host := range want {
			if !hosts.allows(host) {
				t.Errorf("%s does not allow %q", bound, host)
			}
		}
		for _, host := range []string{"evil.example", "evil.example:80", "192.168.1.10:8080", "box.example.ts.net:8080", "[192.168.1.10", "192.168.1.10]", "[192.168.1.10]", "[box.example.ts.net]", "[localhost]", "[::1", "::1]", "::1", "2001:db8::1", "[[::1]]"} {
			if hosts.allows(host) {
				t.Errorf("%s allows %q", bound, host)
			}
		}
	}
	if hosts := allowedHosts(netip.MustParseAddrPort("192.168.1.10:8080"), nil); hosts.allows("192.168.1.10") {
		t.Error("a host without a port is accepted on a port other than 80")
	}
}

func TestListenName(t *testing.T) {
	cases := map[string]string{"myhost:80": "myhost", "127.0.0.1:80": "", ":80": "", "[::]:80": "", "0.0.0.0:80": ""}
	for address, want := range cases {
		if got := listenName(address); got != want {
			t.Errorf("listenName(%q) = %q, want %q", address, got, want)
		}
	}
}

func TestHostWhitelistRefusesRebinding(t *testing.T) {
	h := newHarness(t)
	h.login()
	_, portOnly, _ := strings.Cut(h.server.Listener.Addr().String(), ":")
	for _, host := range []string{"evil.example:" + portOnly, "evil.example", "127.0.0.1:1", "localhost", "[::1]:" + portOnly + "0"} {
		request, _ := http.NewRequest(http.MethodGet, h.server.URL+"/api/meta", nil)
		request.Host = host
		request.AddCookie(&http.Cookie{Name: h.guard.cookieName, Value: h.guard.sessionValue})
		response, err := h.client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusForbidden {
			t.Errorf("Host %q status = %d, want 403", host, response.StatusCode)
		}
	}
	request, _ := http.NewRequest(http.MethodGet, h.server.URL+"/api/meta", nil)
	request.Host = "localhost:" + portOnly
	request.AddCookie(&http.Cookie{Name: h.guard.cookieName, Value: h.guard.sessionValue})
	response, err := h.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("localhost host status = %d", response.StatusCode)
	}
}

func TestLaunchTokenIsOneTimeAndIssuesStrictCookie(t *testing.T) {
	h := newHarness(t)
	bad, err := h.client.Get(h.server.URL + "/?token=wrong")
	if err != nil {
		t.Fatal(err)
	}
	bad.Body.Close()
	if bad.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token status = %d", bad.StatusCode)
	}
	response, err := h.client.Get(h.server.URL + "/?token=" + h.guard.launchToken)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusSeeOther || response.Header.Get("Location") != "/" {
		t.Fatalf("handshake status = %d, location = %q", response.StatusCode, response.Header.Get("Location"))
	}
	var cookie *http.Cookie
	for _, c := range response.Cookies() {
		if c.Name == h.guard.cookieName {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" || len(cookie.Value) != 64 {
		t.Fatalf("session cookie = %+v", cookie)
	}
	replay, err := h.client.Get(h.server.URL + "/?token=" + h.guard.launchToken)
	if err != nil {
		t.Fatal(err)
	}
	replay.Body.Close()
	if replay.StatusCode != http.StatusUnauthorized {
		t.Fatalf("replayed token status = %d", replay.StatusCode)
	}
	if len(h.guard.launchToken) != 64 || len(h.guard.csrfToken) != 64 || h.guard.launchToken == h.guard.csrfToken || h.guard.launchToken == h.guard.sessionValue {
		t.Fatal("tokens are not 256-bit distinct secrets")
	}
}

func TestUnauthenticatedRequestsAreRefused(t *testing.T) {
	h := newHarness(t)
	response := h.do(http.MethodGet, "/api/meta", "", nil)
	if response.StatusCode != http.StatusUnauthorized || response.Header.Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatalf("api status = %d, type = %q", response.StatusCode, response.Header.Get("Content-Type"))
	}
	if code := errorCode(t, response); code != "unauthorized" {
		t.Fatalf("api code = %q", code)
	}
	page := h.do(http.MethodGet, "/", "", nil)
	data, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if page.StatusCode != http.StatusUnauthorized || !strings.Contains(string(data), "launch URL") {
		t.Fatalf("page status = %d, body = %q", page.StatusCode, data)
	}
	forged := h.do(http.MethodGet, "/api/meta", "", map[string]string{"Cookie": h.guard.cookieName + "=forged"})
	forged.Body.Close()
	if forged.StatusCode != http.StatusUnauthorized {
		t.Fatalf("forged cookie status = %d", forged.StatusCode)
	}
	write := h.do(http.MethodPost, "/api/projects/demo/chat/start", `{}`, map[string]string{"Content-Type": "application/json", csrfHeader: h.guard.csrfToken, "Origin": h.server.URL})
	write.Body.Close()
	if write.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated write status = %d", write.StatusCode)
	}
}

func TestWritesRequireOriginCSRFAndJSON(t *testing.T) {
	h := newHarness(t)
	h.login()
	path := "/api/projects/demo/chat/start"
	body := `{"message":"hi"}`
	good := map[string]string{"Content-Type": "application/json", csrfHeader: h.guard.csrfToken, "Origin": h.server.URL}
	cases := []struct {
		name    string
		mutate  func(map[string]string)
		status  int
		message string
	}{
		{"missing csrf", func(m map[string]string) { delete(m, csrfHeader) }, http.StatusForbidden, "csrf"},
		{"wrong csrf", func(m map[string]string) { m[csrfHeader] = "nope" }, http.StatusForbidden, "csrf"},
		{"foreign origin", func(m map[string]string) { m["Origin"] = "http://evil.example" }, http.StatusForbidden, "forbidden_origin"},
		{"no origin or fetch metadata", func(m map[string]string) { delete(m, "Origin") }, http.StatusForbidden, "forbidden_origin"},
		{"cross-site fetch metadata", func(m map[string]string) { m["Sec-Fetch-Site"] = "cross-site" }, http.StatusForbidden, "forbidden_origin"},
		{"form content type", func(m map[string]string) { m["Content-Type"] = "application/x-www-form-urlencoded" }, http.StatusUnsupportedMediaType, "unsupported_media_type"},
		{"text content type", func(m map[string]string) { m["Content-Type"] = "text/plain" }, http.StatusUnsupportedMediaType, "unsupported_media_type"},
	}
	for _, c := range cases {
		headers := map[string]string{}
		for key, value := range good {
			headers[key] = value
		}
		c.mutate(headers)
		response := h.do(http.MethodPost, path, body, headers)
		if response.StatusCode != c.status {
			t.Errorf("%s: status = %d, want %d", c.name, response.StatusCode, c.status)
		}
		if code := errorCode(t, response); code != c.message {
			t.Errorf("%s: code = %q, want %q", c.name, code, c.message)
		}
	}
	if len(h.backend.chatCalls) != 0 {
		t.Fatal("a refused write reached the backend")
	}
	sameSite := map[string]string{"Content-Type": "application/json; charset=utf-8", csrfHeader: h.guard.csrfToken, "Sec-Fetch-Site": "same-origin"}
	h.backend.chatPreview.Launcher = "tmux"
	ok := h.do(http.MethodPost, path, body, sameSite)
	ok.Body.Close()
	if ok.StatusCode != http.StatusOK {
		t.Fatalf("same-origin fetch-metadata write status = %d", ok.StatusCode)
	}
	huge := strings.Repeat("a", maxRequestBody+10)
	big := h.post(path, `{"message":"`+huge+`"}`)
	if big.StatusCode != http.StatusBadRequest || errorCode(t, big) != "invalid_request" {
		t.Fatalf("oversized body status = %d", big.StatusCode)
	}
}

func TestResponsesCarryOfflineContentSecurityPolicy(t *testing.T) {
	h := newHarness(t)
	check := func(label string, response *http.Response) {
		t.Helper()
		response.Body.Close()
		if response.Header.Get("Content-Security-Policy") != contentPolicy {
			t.Errorf("%s: CSP = %q", label, response.Header.Get("Content-Security-Policy"))
		}
		if response.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: missing nosniff", label)
		}
	}
	check("unauthenticated page", h.do(http.MethodGet, "/", "", nil))
	forbidden, _ := http.NewRequest(http.MethodGet, h.server.URL+"/", nil)
	forbidden.Host = "evil.example"
	response, err := h.client.Do(forbidden)
	if err != nil {
		t.Fatal(err)
	}
	check("forbidden host", response)
	h.login()
	check("index", h.do(http.MethodGet, "/", "", nil))
	check("api", h.do(http.MethodGet, "/api/meta", "", nil))
	check("missing asset", h.do(http.MethodGet, "/assets/none.js", "", nil))
	for _, banned := range []string{"unsafe-inline", "unsafe-eval", "http:", "https:", "*"} {
		if strings.Contains(contentPolicy, banned) {
			t.Errorf("CSP contains %q", banned)
		}
	}
	for _, required := range []string{"default-src 'self'", "script-src 'self'", "style-src 'self'", "base-uri 'none'", "frame-ancestors 'none'"} {
		if !strings.Contains(contentPolicy, required) {
			t.Errorf("CSP lacks %q", required)
		}
	}
}

func TestAssetRoutingAndFallback(t *testing.T) {
	h := newHarness(t)
	h.login()
	index := h.do(http.MethodGet, "/", "", nil)
	indexBody, _ := io.ReadAll(index.Body)
	index.Body.Close()
	if index.StatusCode != http.StatusOK || !strings.HasPrefix(index.Header.Get("Content-Type"), "text/html") || len(indexBody) == 0 {
		t.Fatalf("index status = %d, type = %q", index.StatusCode, index.Header.Get("Content-Type"))
	}
	route := h.do(http.MethodGet, "/board/some/route", "", nil)
	routeBody, _ := io.ReadAll(route.Body)
	route.Body.Close()
	if route.StatusCode != http.StatusOK || string(routeBody) != string(indexBody) {
		t.Fatalf("SPA fallback status = %d", route.StatusCode)
	}
	for _, path := range []string{"/assets/missing.js", "/assets/" + strings.Repeat("a", maxPathSegment+1)} {
		response := h.do(http.MethodGet, path, "", nil)
		response.Body.Close()
		if response.StatusCode != http.StatusNotFound {
			t.Errorf("%s status = %d, want 404", path, response.StatusCode)
		}
	}
	unknown := h.do(http.MethodGet, "/api/nothing", "", nil)
	if unknown.StatusCode != http.StatusNotFound || errorCode(t, unknown) != "not_found" {
		t.Fatalf("unknown API path status = %d", unknown.StatusCode)
	}
	if validAssetPath("../x") || validAssetPath("") || validAssetPath(strings.Repeat("a/", 600)) || !validAssetPath("assets/app.js") {
		t.Fatal("validAssetPath boundaries are wrong")
	}
}

func TestConcurrentInstancesIsolateSessionCookies(t *testing.T) {
	first := newHarness(t)
	second := newHarness(t)
	second.client.Jar = first.client.Jar
	if first.guard.cookieName == second.guard.cookieName {
		t.Fatalf("instances share cookie name %q", first.guard.cookieName)
	}
	first.login()
	second.login()
	first.backend.chatPreview.Launcher = "tmux"
	second.backend.chatPreview.Launcher = "tmux"
	for label, instance := range map[string]*harness{"first": first, "second": second} {
		meta := instance.do(http.MethodGet, "/api/meta", "", nil)
		meta.Body.Close()
		if meta.StatusCode != http.StatusOK {
			t.Fatalf("%s /api/meta status = %d, want 200", label, meta.StatusCode)
		}
		write := instance.post("/api/projects/demo/chat/start", `{"message":"hello"}`)
		write.Body.Close()
		if write.StatusCode != http.StatusOK {
			t.Fatalf("%s POST chat/start status = %d, want 200", label, write.StatusCode)
		}
		if len(instance.backend.chatCalls) != 1 {
			t.Fatalf("%s chat calls = %v, want 1", label, instance.backend.chatCalls)
		}
	}
}
