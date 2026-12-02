package launch

import (
	"context"
	"strconv"

	"github.com/dualface/kander/v2/internal/remote"
)

// proveNativeResumeSession settles the session a native resume continues when
// SESSION names a resumable agent without a session ID, as a start or takeover
// on a launcher that neither marks the pane nor reports the session records it.
// It proves the session with the adoption scan of the stopped execution and
// returns it with an empty warning. When no single session is proven it
// returns the bare session and the launch_warning that names the reason: the
// resume then starts a new session, because resuming an empty ID continues no
// session at all.
func proveNativeResumeSession(ctx context.Context, provider sessionProvider, service *remote.Session, credential remote.Credential, bare AgentSession, startedAt, cwd string) (AgentSession, string) {
	task, agent := credential.TaskID, bare.Agent
	repairer, ok := provider.(sessionMarkerRepairer)
	if !ok {
		return bare, t("launch.native_resume_new_session_unprovable", task, agent)
	}
	candidates, err := proveLaunchSession(ctx, repairer, service, credential, startedAt, cwd)
	switch {
	case err != nil:
		return bare, t("launch.native_resume_new_session_scan_failed", task, agent, err.Error())
	case len(candidates) == 0:
		return bare, t("launch.native_resume_new_session_unmatched", task, agent)
	case len(candidates) > 1:
		return bare, t("launch.native_resume_new_session_ambiguous", task, agent, strconv.Itoa(len(candidates)))
	}
	return AgentSession{Agent: agent, Reference: candidates[0]}, ""
}
