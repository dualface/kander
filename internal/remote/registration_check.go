package remote

import (
	"context"
	"errors"
	"os"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
)

type RegistrationError struct {
	Reason  string
	Renamed bool
}

func (e RegistrationError) Error() string { return e.Reason }

func CheckRegistration(ctx context.Context, c *client.Client, reg ProjectRegistration, home string) error {
	cfg, err := registrationConfig(reg)
	if err != nil {
		return err
	}
	project, err := registeredProject(ctx, c, reg, cfg)
	if err != nil {
		return err
	}
	if api.IsLocalRemote(project.Remote) {
		binding, bindingErr := ResolveRepositoryBinding(ctx, home, reg.Root, true)
		if bindingErr != nil && !errors.Is(bindingErr, ErrUnsafeOrigin) {
			return bindingErr
		}
		if binding.Local != project.Remote {
			return RegistrationError{Reason: config.Text("host.check_local", reg.Root)}
		}
		return nil
	}
	origin, err := ResolveGitRemote(ctx, reg.Root)
	if err != nil {
		return err
	}
	if project.Remote == "" || origin != project.Remote {
		return RegistrationError{Reason: config.Text("host.check_remote", reg.Root, origin, project.Remote)}
	}
	return nil
}

func RegistrationUndecided(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	var refused *api.Error
	return ctx.Err() != nil || client.IsUnreachable(err) || errors.As(err, &refused) && refused.Code != api.CodeNotFound
}

func registrationConfig(reg ProjectRegistration) (*config.Config, error) {
	if info, err := os.Stat(reg.Root); err != nil || !info.IsDir() {
		return nil, RegistrationError{Reason: config.Text("host.check_missing_dir", reg.Root)}
	}
	if _, ok := RegistrationRoot(reg.Root); !ok {
		return nil, RegistrationError{Reason: config.Text("host.check_not_git", reg.Root)}
	}
	cfg, err := config.LoadFor(reg.Root)
	if err != nil {
		return nil, RegistrationError{Reason: config.Text("host.check_config", reg.Root, err.Error())}
	}
	if config.ServerURL(cfg) != reg.ServerURL || cfg.Project.Name != reg.Project ||
		cfg.Project.ID != "" && cfg.Project.ID != reg.EffectiveProjectID() {
		return nil, RegistrationError{Reason: config.Text("host.check_binding", reg.Root, reg.Project, reg.ServerURL)}
	}
	return cfg, nil
}

func registeredProject(ctx context.Context, c *client.Client, reg ProjectRegistration, cfg *config.Config) (api.Project, error) {
	info, err := c.Project(reg.EffectiveProjectID()).Info(ctx)
	if err != nil {
		return api.Project{}, err
	}
	if info.Name != reg.Project {
		if cfg != nil && cfg.Project.ID != "" {
			return api.Project{}, RegistrationError{Renamed: true, Reason: projectRenamedError(reg.Project, info).Error()}
		}
		return api.Project{}, RegistrationError{Renamed: true, Reason: projectRenamedNoIDError(reg.Project, info).Error()}
	}
	return info, nil
}
