package remote

import (
	"context"
	"errors"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
)

type gitRunner func(context.Context, string, ...string) (string, error)

// gitTransport uses logical service refs. Only the local implementation maps
// evidence names to private refs in the shared repository.
type gitTransport interface {
	Verify(context.Context, string) error
	VerifyDeletion(context.Context, string) error
	ListRefs(context.Context, string, ...string) (string, error)
	CreateRef(context.Context, string, string, string, bool) error
	UpdateRef(context.Context, string, string, string, string) error
	DeleteRefs(context.Context, string, []string) error
	FetchObject(context.Context, string, string) error
	Serves(context.Context, string, string) error
	FetchTarget(context.Context, string, string) (string, error)
}

func (s *Session) transport() gitTransport {
	return s.newTransport(gitCommand)
}
func (s *Session) newTransport(run gitRunner) gitTransport {
	if api.IsLocalRemote(s.Info.Remote) {
		return localTransport{expected: s.Info.Remote, home: s.Home, runGit: run}
	}
	return originTransport{expected: s.Info.Remote, git: run}
}

func observeTransportRef(ctx context.Context, t gitTransport, dir, ref, commit string) (bool, error) {
	text, err := t.ListRefs(ctx, dir, ref)
	if err != nil {
		return false, err
	}
	if text == "" {
		return false, nil
	}
	if text != commit+"\t"+ref {
		if _, ok := t.(localTransport); ok {
			return false, localGitFailure("git_ref_conflict")
		}
		return false, errors.New(config.Text("remote.git_ref_conflict"))
	}
	return true, nil
}

// transportFailure keeps local diagnostics independent of origin terminology.
func (s *Session) transportFailure(id string, args ...any) error {
	if api.IsLocalRemote(s.Info.Remote) {
		return localGitFailure(id, args...)
	}
	return errors.New(config.Text("remote."+id, args...))
}
