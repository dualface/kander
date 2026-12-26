package builtin

import (
	"embed"
	"path"

	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/terminal/direct"
	"github.com/dualface/kander/v2/internal/terminal/herdr"
	"github.com/dualface/kander/v2/internal/terminal/herdrcore"
)

const (
	Herdr               = "herdr"
	HerdrExecutable     = "herdr"
	HerdrCore           = "herdr-core"
	HerdrCoreExecutable = "hc"
	Luvus               = "luvus"
	LuvusExecutable     = "luvus"
	Tmux                = "tmux"
	TmuxSession         = "tmux-session"
	TmuxExecutable      = "tmux"
	TmuxSessionHint     = "tmux new -A -s kander"
)

//go:embed definitions/*.json
var definitions embed.FS

func init() {
	registerHooks()
	terminal.Register(direct.New(direct.Foreground))
	terminal.Register(direct.New(direct.Console))
	entries, err := definitions.ReadDir("definitions")
	if err != nil {
		panic(err)
	}
	for _, entry := range entries {
		name := path.Join("definitions", entry.Name())
		data, err := definitions.ReadFile(name)
		if err != nil {
			panic(err)
		}
		terminal.RegisterDefinition(name, data)
	}
}

func Definition(name string) (*terminal.Definition, error) {
	source := path.Join("definitions", name+".json")
	data, err := definitions.ReadFile(source)
	if err != nil {
		return nil, err
	}
	return terminal.DecodeDefinition(source, data)
}

func DefinitionBackend(name, launcher string, getenv func(string) string) (terminal.Backend, error) {
	def, err := Definition(name)
	if err != nil {
		return nil, err
	}
	return terminal.NewDeclarativeBackend(def, launcher, getenv)
}

type builtinHook struct {
	name string
	hook terminal.Hook
}

func builtinHooks() []builtinHook {
	return []builtinHook{
		{"herdr-socket-session", herdr.ReportSession},
		{"herdr-socket-focus", herdr.FocusPane},
		{"herdr-core-place-tab", herdrcore.PlaceTab},
		{"herdr-core-background-ready", herdrcore.BackgroundReady},
	}
}

func registerHooks() {
	for _, entry := range builtinHooks() {
		terminal.RegisterHook(entry.name, entry.hook)
	}
	terminal.RegisterOriginSpaceCapturer("herdr-core-place-tab", herdrcore.SnapshotCallerSpace)
	terminal.RegisterOriginReadyChecker("herdr-socket-session", herdr.CheckOriginReady)
}
