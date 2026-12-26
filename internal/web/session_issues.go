package web

import (
	"context"

	"github.com/dualface/kander/v2/internal/cli"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/remote"
)

func (b *sessionBackend) IssueProvider() issue.IssueProvider {
	return cli.IssueProvider()
}

func (b *sessionBackend) ResolveIssueRepo(ctx context.Context, provider issue.IssueProvider) (issue.Repository, error) {
	if provider == nil {
		return issue.Repository{}, issue.NewError(issue.ErrorCLIUnavailable, "issues", "no issue provider is registered")
	}
	return provider.ResolveRepository(ctx, b.cwd, "")
}

func (b *sessionBackend) IssueIndex(ctx context.Context) (issue.Index, error) {
	return issue.RemoteIndex(ctx, b.session)
}

func (b *sessionBackend) ReadIssueCache(repo issue.Repository, number int) (issue.IssueSnapshot, bool) {
	root, err := b.session.LocalDataRoot()
	if err != nil {
		return issue.IssueSnapshot{}, false
	}
	return issue.ReadCachedSnapshot(root, repo, number)
}

func (b *sessionBackend) WriteIssueCache(snapshot issue.IssueSnapshot) error {
	root, err := b.session.LocalDataRoot()
	if err != nil {
		return err
	}
	return issue.WriteCachedSnapshot(root, snapshot, issue.DefaultCacheBounds())
}

func configuredAgentLanguage() string {
	cfg, err := config.Load(false)
	if err != nil {
		return ""
	}
	return cfg.AgentLanguage
}

func (b *sessionBackend) ImportIssue(ctx context.Context, provider issue.IssueProvider, repo issue.Repository, number int, opts issue.ImportOptions) (issue.ImportResult, error) {
	if opts.Language == "" {
		opts.Language = configuredAgentLanguage()
	}
	return issue.ImportRemote(ctx, b.session, provider, repo, number, opts)
}

func (b *sessionBackend) PreviewTriage(agent, launcher string) (launch.TriagePreview, error) {
	return launch.PreviewTriage(agent, launcher)
}

func (b *sessionBackend) StartIssueTriage(ctx context.Context, provider issue.IssueProvider, repo issue.Repository, number int, opts issue.TriageOptions, refine bool) (issue.TriageOutcome, error) {
	return issue.StartRemoteTriage(ctx, b.session, provider, remote.ProjectDir(b.cwd), repo, number, opts, refine)
}

func (b *sessionBackend) StartIssueResult(ctx context.Context, provider issue.ResultProvider, repo issue.Repository, number int, opts issue.TriageOptions) (issue.TriageOutcome, error) {
	root, err := b.session.LocalDataRoot()
	if err != nil {
		return issue.TriageOutcome{}, err
	}
	return issue.StartResult(issue.WithRemoteResult(ctx, b.session, remote.ProjectDir(b.cwd)), provider, root, repo, number, opts)
}
