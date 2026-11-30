package menu

import (
	"context"
	"errors"
	"os"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/svcinstall"
)

// unmanagedService reads a disabled service's definition without probing its process.
func unmanagedService(ctx context.Context, kind svcinstall.Kind, r *SetupResult) ServiceOutcome {
	out := ServiceOutcome{Kind: kind, Unmanaged: true}
	inst, found, err := lookupService(ctx, kind)
	if err != nil {
		r.fail(err)
	} else if found && inst.Managed {
		out.Definition = &inst
	}
	return out
}

func reportUnmanagedService(o ServiceOutcome) {
	if o.Definition == nil {
		return
	}
	hint(config.Text("setup.service_unmanaged", o.Kind))
	suggest(config.Text("setup.service_unmanaged_action"), "kander service uninstall "+string(o.Kind))
	if o.Kind == svcinstall.KindWorker {
		hint(config.Text("setup.worker_unmanaged_start"))
	}
	entry, err := install.GlobalEntry()
	if errors.Is(err, install.ErrNoGlobalEntry) {
		hint(config.Text("setup.service_unmanaged_no_entry", o.Definition.Spec.Executable))
		return
	}
	if err != nil {
		warning(err.Error())
		return
	}
	defined := o.Definition.Spec.Executable
	a, aerr := os.Stat(defined)
	b, berr := os.Stat(entry)
	if aerr != nil || berr != nil || !os.SameFile(a, b) {
		hint(config.Text("setup.service_unmanaged_entry", defined, entry))
	}
}
