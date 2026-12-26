package svcinstall

import (
	"encoding/xml"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden files")

var (
	linuxWorker = Spec{Kind: KindWorker, Executable: "/home/alice/.local/bin/kander", Args: []string{"worker"},
		ClientHome: "/srv/kander client", WorkDir: "/srv/kander client", LogPath: "/srv/kander client/worker.log"}
	linuxServer = Spec{Kind: KindServer, Executable: "/home/alice/.local/bin/kander",
		Args:    []string{"server", "start", "--foreground", "--data", "/home/alice/.local/share/kander-server", "--listen", "127.0.0.1:7878", "--ttl", "1m30s", "--renew", "30s"},
		WorkDir: "/home/alice/.local/share/kander-server", LogPath: "/home/alice/.local/share/kander-server/server.log"}
	macWorker = Spec{Kind: KindWorker, Executable: "/opt/homebrew/bin/kander", Args: []string{"worker"},
		ClientHome: "/Users/alice/kander-client", WorkDir: "/Users/alice/kander-client", LogPath: "/Users/alice/kander-client/worker.log"}
	macServer = Spec{Kind: KindServer, Executable: "/opt/homebrew/bin/kander",
		Args:    []string{"server", "start", "--foreground", "--data", "/Users/alice/.local/share/kander-server", "--listen", "127.0.0.1:7878", "--ttl", "1m30s", "--renew", "30s"},
		WorkDir: "/Users/alice/.local/share/kander-server", LogPath: "/Users/alice/.local/share/kander-server/server.log"}
	windowsWorker = Spec{Kind: KindWorker, Executable: `C:\Users\alice\.local\bin\kander.exe`, Args: []string{"worker"},
		ClientHome: `D:\kander client`, WorkDir: `D:\kander client`, LogPath: `D:\kander client\worker.log`}
	windowsServer = Spec{Kind: KindServer, Executable: `C:\Users\alice\.local\bin\kander.exe`,
		Args:    []string{"server", "start", "--foreground", "--data", `C:\Users\alice\.local\share\kander-server`, "--listen", "127.0.0.1:7878", "--ttl", "1m30s", "--renew", "30s"},
		WorkDir: `C:\Users\alice\.local\share\kander-server`, LogPath: `C:\Users\alice\.local\share\kander-server\server.log`}
)

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("%s differs; run go test -run Golden -update\n--- got\n%s", name, got)
	}
}

func TestGoldenDefinitions(t *testing.T) {
	cases := []struct {
		name   string
		p      platform
		spec   Spec
		schema int
		must   []string
		forbid []string
	}{
		{"systemd_worker.service.golden", systemd{dir: "/u"}, linuxWorker, markerSchema, []string{"Restart=always", "KillMode=process", `Environment="KANDER_MANAGED=1"`, `Environment="KANDER_CLIENT_HOME=/srv/kander client"`}, nil},
		{"systemd_server.service.golden", systemd{dir: "/u"}, linuxServer, markerSchema, []string{"Restart=always", `Environment="KANDER_MANAGED=1"`, `"--data" "/home/alice/.local/share/kander-server"`}, nil},
		{"launchd_worker.plist.golden", launchd{dir: "/l", uid: "501"}, macWorker, markerSchema, []string{"<key>KeepAlive</key>\n\t<true/>", "<key>AbandonProcessGroup</key>\n\t<true/>", "<string>/opt/homebrew/bin/kander</string>", "<key>KANDER_CLIENT_HOME</key>"}, nil},
		{"launchd_server.plist.golden", launchd{dir: "/l", uid: "501"}, macServer, markerSchema, []string{"<key>KeepAlive</key>", "<key>AbandonProcessGroup</key>", "<key>KANDER_MANAGED</key>"}, nil},
		{"schtasks_worker.xml.golden", schtasks{user: `HOST\alice`}, windowsWorker, schtasksMarkerSchema, []string{"<LogonTrigger>", "<RestartOnFailure>", "<ExecutionTimeLimit>PT0S</ExecutionTimeLimit>", `<Command>%SystemRoot%\System32\conhost.exe</Command>`, `service run --log "D:\kander client\worker.log" --client-home "D:\kander client" -- worker`}, []string{"cmd.exe"}},
		{"schtasks_server.xml.golden", schtasks{user: `HOST\alice`}, windowsServer, schtasksMarkerSchema, []string{"<LogonTrigger>", "<RestartOnFailure>", "<ExecutionTimeLimit>PT0S</ExecutionTimeLimit>", `<Command>%SystemRoot%\System32\conhost.exe</Command>`, `service run --log C:\Users\alice\.local\share\kander-server\server.log -- server start --foreground`}, []string{"cmd.exe"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := c.p.render(c.spec)
			if err != nil {
				t.Fatal(err)
			}
			golden(t, c.name, got)
			for _, line := range c.must {
				if !strings.Contains(string(got), line) {
					t.Fatalf("%s lacks %q", c.name, line)
				}
			}
			for _, line := range c.forbid {
				if strings.Contains(string(got), line) {
					t.Fatalf("%s unexpectedly contains %q", c.name, line)
				}
			}
			m, ok := decodeMarker(got)
			if !ok || !sameMarker(m, marker{Schema: c.schema, Spec: c.spec}) {
				t.Fatalf("the marker does not give the spec back: %+v %v", m, ok)
			}
		})
	}
}

func TestDefinitionsWithoutClientHome(t *testing.T) {
	for _, p := range []platform{systemd{dir: "/u"}, launchd{dir: "/l", uid: "501"}, schtasks{user: "alice"}} {
		spec := linuxServer
		if p.name() == "schtasks" {
			spec = windowsServer
		}
		got, err := p.render(spec)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(got), "KANDER_CLIENT_HOME") {
			t.Fatalf("%s: a definition without a client home names one", p.name())
		}
		if p.name() == "schtasks" {
			if strings.Contains(string(got), "--client-home") {
				t.Fatalf("schtasks: a definition without a client home sets --client-home")
			}
			if !strings.Contains(string(got), "service run --log ") {
				t.Fatalf("schtasks: missing internal service runner")
			}
		} else if !strings.Contains(string(got), "KANDER_MANAGED") {
			t.Fatalf("%s: no managed mode", p.name())
		}
	}
	unit, _ := systemd{dir: "/u"}.render(linuxServer)
	if strings.Contains(string(unit), "KillMode") {
		t.Fatal("the server unit keeps the default kill mode")
	}
}

func TestMarkerIsPlainASCIIWithoutHyphens(t *testing.T) {
	spec := linuxWorker
	spec.ClientHome = "/home/愛/k--x"
	line, err := encodeMarker(spec)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.TrimPrefix(line, markerPrefix)
	for _, r := range body {
		if r > 0x7f || r == '-' {
			t.Fatalf("the marker carries %q: %s", r, line)
		}
	}
	m, ok := decodeMarker([]byte("<!-- " + line + " -->"))
	if !ok || m.ClientHome != spec.ClientHome {
		t.Fatalf("decoded %+v %v", m, ok)
	}
}

func TestRenderRefusesValuesTheDefinitionCannotCarry(t *testing.T) {
	bad := linuxWorker
	bad.ClientHome = "/x\ny"
	if _, err := (systemd{}).render(bad); err == nil {
		t.Fatal("a newline was accepted")
	}
	relative := linuxWorker
	relative.Executable = "kander"
	if _, err := (launchd{}).render(relative); err == nil {
		t.Fatal("a relative executable was accepted")
	}
	for _, value := range []string{"D:\\x\ny", "relative\\path", `D:\a"b`, `D:\dir\`} {
		w := windowsWorker
		w.ClientHome = value
		if _, err := (schtasks{user: "a"}).render(w); err == nil {
			t.Fatalf("schtasks accepted %q", value)
		}
	}
}

func parseWinCommandLine(cmdLine string) []string {
	var args []string
	i := 0
	for i < len(cmdLine) {
		for i < len(cmdLine) && (cmdLine[i] == ' ' || cmdLine[i] == '\t') {
			i++
		}
		if i >= len(cmdLine) {
			break
		}
		var b strings.Builder
		inQuotes := false
		for i < len(cmdLine) {
			if cmdLine[i] == '\\' {
				slashes := 0
				for i < len(cmdLine) && cmdLine[i] == '\\' {
					slashes++
					i++
				}
				if i < len(cmdLine) && cmdLine[i] == '"' {
					for range slashes / 2 {
						b.WriteByte('\\')
					}
					if slashes%2 == 1 {
						b.WriteByte('"')
						i++
						continue
					}
				} else {
					for range slashes {
						b.WriteByte('\\')
					}
					continue
				}
			}
			if cmdLine[i] == '"' {
				if inQuotes && i+1 < len(cmdLine) && cmdLine[i+1] == '"' {
					b.WriteByte('"')
					i += 2
					continue
				}
				inQuotes = !inQuotes
				i++
				continue
			}
			if !inQuotes && (cmdLine[i] == ' ' || cmdLine[i] == '\t') {
				break
			}
			b.WriteByte(cmdLine[i])
			i++
		}
		args = append(args, b.String())
	}
	return args
}

func TestSchtasksCarriesSpecialCharactersRoundTrip(t *testing.T) {
	spec := Spec{
		Kind:       KindServer,
		Executable: `C:\Program Files\Kander & Co\100% bin\kander.exe`,
		Args:       []string{"server", "start", "--foreground", "--data", `D:\data & logs\50% srv`, "--listen", "127.0.0.1:7878", "--ttl", "1m30s", "--renew", "30s"},
		ClientHome: `D:\a & b\100% ok`,
		WorkDir:    `D:\data & logs\50% srv`,
		LogPath:    `D:\data & logs\50% srv\server.log`,
	}
	rendered, err := (schtasks{user: `HOST\alice`}).render(spec)
	if err != nil {
		t.Fatal(err)
	}
	var task struct {
		Command   string `xml:"Actions>Exec>Command"`
		Arguments string `xml:"Actions>Exec>Arguments"`
		WorkDir   string `xml:"Actions>Exec>WorkingDirectory"`
	}
	if err := xml.Unmarshal([]byte(xmlDeclaration.ReplaceAllString(string(rendered), "")), &task); err != nil {
		t.Fatal(err)
	}
	if task.Command != `%SystemRoot%\System32\conhost.exe` {
		t.Fatalf("command=%q", task.Command)
	}
	if task.WorkDir != spec.WorkDir {
		t.Fatalf("workdir=%q want %q", task.WorkDir, spec.WorkDir)
	}
	got := parseWinCommandLine(task.Arguments)
	want := []string{
		"--headless",
		spec.Executable,
		"service", "run",
		"--log", spec.LogPath,
		"--client-home", spec.ClientHome,
		"--",
	}
	want = append(want, spec.Args...)
	if !slices.Equal(got, want) {
		t.Fatalf("parsed args:\ngot  %q\nwant %q", got, want)
	}
}

func TestSystemdQuotesSpecifiersAndVariables(t *testing.T) {
	spec := linuxWorker
	spec.Executable = `/opt/a%b$c "d"\e/kander`
	got, err := systemd{}.render(spec)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `ExecStart="/opt/a%%b$$c \"d\"\\e/kander" "worker"`) {
		t.Fatalf("ExecStart is not quoted:\n%s", got)
	}
}
