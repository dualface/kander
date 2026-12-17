package launch

import (
	"fmt"
	"reflect"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/remote"
)

func prefixPath(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "." + name
}

func addArtifactRefDocs(m map[string]command.SchemaFieldMeta, prefix string, required bool) {
	m[prefixPath(prefix, "task_id")] = command.SchemaFieldMeta{Required: required, Description: "Task ID owning the referenced artifact."}
	m[prefixPath(prefix, "path")] = command.SchemaFieldMeta{Required: required, Description: "Card-relative canonical path of the artifact."}
}

func addDispatchIntegrationDocs(m map[string]command.SchemaFieldMeta, prefix string) {
	p := func(name string) string { return prefixPath(prefix, name) }
	m[p("integration_id")] = command.SchemaFieldMeta{Description: "Server integration receipt ID when integrated through coordinator integrate."}
	m[p("integration_execution")] = command.SchemaFieldMeta{Description: "Execution ID of the coordinator that published the integration."}
	m[p("integration_generation")] = command.SchemaFieldMeta{Description: "Claim generation of the coordinator that published the integration."}
	m[p("dispatch_id")] = command.SchemaFieldMeta{Required: true, Description: "Dispatch ID bound to this wrap-up integration."}
	m[p("task_id")] = command.SchemaFieldMeta{Required: true, Description: "Task ID whose work was integrated."}
	m[p("cwd")] = command.SchemaFieldMeta{Required: true, Description: "Absolute path to the Git checkout used to verify integration (or project:<id> in server records)."}
	m[p("source_commit")] = command.SchemaFieldMeta{Required: true, Description: "Full 40-character SHA of the integrated delivery commit."}
	m[p("review_target")] = command.SchemaFieldMeta{Required: true, Description: "Full 40-character SHA of the closed review target commit."}
	m[p("review_base")] = command.SchemaFieldMeta{Required: true, Description: "Full 40-character SHA of the closed review base commit."}
	m[p("rebased_base")] = command.SchemaFieldMeta{Description: "Full 40-character SHA of the rebased base when source_commit differs from review_target."}
	m[p("target_commit")] = command.SchemaFieldMeta{Required: true, Description: "Full 40-character SHA of the integration target commit containing source_commit."}
	m[p("target_ref")] = command.SchemaFieldMeta{Required: true, Description: "Full Git ref of the integration target (for example refs/heads/v2 or refs/remotes/origin/v2)."}
	m[p("author")] = command.SchemaFieldMeta{Required: true, Description: "Coordinator or agent identity that verified the integration."}
	m[p("basis")] = command.SchemaFieldMeta{Required: true, Description: "Summary of the integration verification basis."}
	m[p("verified_at")] = command.SchemaFieldMeta{Description: "RFC 3339 timestamp of Git verification; populated automatically if omitted."}
}

func addDispatchEvidenceDocs(m map[string]command.SchemaFieldMeta, prefix string) {
	p := func(name string) string { return prefixPath(prefix, name) }
	m[p("fix")] = command.SchemaFieldMeta{Description: "Review finding binding required for fix rounds and forbidden for sync/wrap-up rounds."}
	m[p("fix.batch_id")] = command.SchemaFieldMeta{Required: true, Description: "Review batch ID containing the findings to fix."}
	m[p("fix.findings")] = command.SchemaFieldMeta{Required: true, Description: "List of review findings assigned to this fix round."}
	m[p("fix.findings[].run_id")] = command.SchemaFieldMeta{Required: true, Description: "Review run ID that produced the finding."}
	m[p("fix.findings[].finding_id")] = command.SchemaFieldMeta{Required: true, Description: "Finding identifier within the review run."}
	m[p("fix.findings[].previous_run_id")] = command.SchemaFieldMeta{Description: "Predecessor run ID when the finding came from an incremental re-review."}
	m[p("fix.findings[].section")] = command.SchemaFieldMeta{Values: []string{"FINDINGS", "NON_BLOCKING"}, Description: "Report section where the finding appeared."}
	m[p("fix.authors")] = command.SchemaFieldMeta{Description: "Author disposition records referenced by this fix round."}
	m[p("fix.authors[].finding")] = command.SchemaFieldMeta{Required: true, Description: "Finding referenced by the author disposition record."}
	m[p("fix.authors[].finding.run_id")] = command.SchemaFieldMeta{Required: true, Description: "Review run ID of the referenced finding."}
	m[p("fix.authors[].finding.finding_id")] = command.SchemaFieldMeta{Required: true, Description: "Finding ID within the review run."}
	m[p("fix.authors[].record_id")] = command.SchemaFieldMeta{Required: true, Description: "Author disposition record ID."}
	m[p("fix.authors[].author")] = command.SchemaFieldMeta{Required: true, Description: "Author of the referenced disposition record."}
	m[p("fix.authors[].artifact")] = command.SchemaFieldMeta{Required: true, Description: "Card-relative disposition artifact reference."}
	addArtifactRefDocs(m, p("fix.authors[].artifact"), true)
	m[p("wrap_up")] = command.SchemaFieldMeta{Description: "Integration binding required for wrap-up rounds and forbidden for fix/sync rounds."}
	m[p("wrap_up.artifact")] = command.SchemaFieldMeta{Description: "Wrap-up integration artifact reference; defaults to dispatches/<dispatch_id>/integration.json."}
	addArtifactRefDocs(m, p("wrap_up.artifact"), false)
	m[p("wrap_up.git")] = command.SchemaFieldMeta{Required: true, Description: "Git ancestry and target verification facts for the wrap-up."}
	addDispatchIntegrationDocs(m, p("wrap_up.git"))
}

func addDispatchInputDocs(m map[string]command.SchemaFieldMeta, prefix string) {
	p := func(name string) string { return prefixPath(prefix, name) }
	m[p("dispatch_id")] = command.SchemaFieldMeta{Description: "Unique dispatch ID; generated automatically when omitted."}
	m[p("task_id")] = command.SchemaFieldMeta{Required: true, Description: "Target task ID for the dispatch."}
	m[p("kind")] = command.SchemaFieldMeta{Required: true, Values: []string{"fix", "sync", "wrap-up", "check-integration"}, Description: "Dispatch round kind."}
	m[p("message")] = command.SchemaFieldMeta{Required: true, Description: "Instruction message delivered to the executing agent."}
	m[p("base")] = command.SchemaFieldMeta{Required: true, Description: "Full 40-character base commit SHA for the round."}
	m[p("evidence")] = command.SchemaFieldMeta{Description: "Round-specific evidence binding (fix for fix rounds, wrap_up for wrap-up rounds, omitted for sync)."}
	addDispatchEvidenceDocs(m, p("evidence"))
	m[p("references")] = command.SchemaFieldMeta{Description: "Optional card-relative artifact references attached to the dispatch."}
	addArtifactRefDocs(m, p("references[]"), true)
	m[p("created_at")] = command.SchemaFieldMeta{Description: "RFC 3339 creation timestamp; server assigns when omitted."}
	m[p("confirm_by")] = command.SchemaFieldMeta{Description: "RFC 3339 acceptance deadline; server assigns when omitted."}
}

func LaunchSchemaDocument(name string) (command.SchemaDocument, error) {
	switch name {
	case "dispatch prepare":
		docs := map[string]command.SchemaFieldMeta{}
		addDispatchInputDocs(docs, "")
		return command.BuildSchema(name, reflect.TypeFor[board.DispatchInput](), docs)
	case "dispatch authorize-wrap-up":
		docs := map[string]command.SchemaFieldMeta{
			"task_id":           {Required: true, Description: "Task ID of the stopped group member to wrap up."},
			"dispatch_id":       {Required: true, Description: "Wrap-up dispatch ID to authorize."},
			"expected_revision": {Description: "Expected dispatch revision for compare-and-swap (optional when intent prepares the dispatch)."},
			"intent":            {Description: "Optional wrap-up DispatchInput to prepare atomically before authorizing."},
			"author":            {Required: true, Description: "Identity of the orchestrator or user authorizing wrap-up on behalf."},
			"reason":            {Required: true, Description: "Reason why wrap-up is authorized on behalf of the stopped executor."},
			"reclaim_decision":  {Description: "Optional user decision reference when authorizing wrap-up after a reclaim."},
		}
		addDispatchInputDocs(docs, "intent")
		return command.BuildSchema(name, reflect.TypeFor[WrapUpRequest](), docs)
	case "coordinator claim":
		return command.BuildSchema(name, reflect.TypeFor[board.CoordinatorClaim](), map[string]command.SchemaFieldMeta{
			"group_id":          {Required: true, Description: "Task group ID to claim coordination for."},
			"expected_revision": {Description: "Expected checkpoint revision (0 for initial claim)."},
			"expected_epoch":    {Description: "Expected coordinator epoch (0 for initial claim)."},
			"owner":             {Required: true, Description: "Coordinator agent or user identity claiming the group."},
			"token":             {Required: true, Description: "Opaque coordinator token for authority checks."},
			"basis":             {Required: true, Description: "Justification or handover basis for claiming coordination."},
			"members":           {Required: true, Description: "Ordered list of task IDs belonging to the group."},
		})
	case "coordinator reconcile":
		return command.BuildSchema(name, reflect.TypeFor[board.CoordinatorReconcile](), map[string]command.SchemaFieldMeta{
			"cwd":                           {Description: "Absolute path to the group Git worktree used for local verification; defaults to current directory."},
			"group_id":                      {Required: true, Description: "Task group ID being reconciled."},
			"expected_revision":             {Required: true, Description: "Expected coordinator checkpoint revision."},
			"authority":                     {Required: true, Description: "Active coordinator authority credentials."},
			"authority.owner":               {Required: true, Description: "Coordinator owner recorded in the checkpoint."},
			"authority.token":               {Required: true, Description: "Coordinator token recorded in the checkpoint."},
			"authority.epoch":               {Required: true, Description: "Current coordinator epoch."},
			"members":                       {Required: true, Description: "Map from member task ID to observed card revision, dispatch, and delivery state."},
			"members.<key>.revision":        {Required: true, Description: "Observed card revision for this member."},
			"members.<key>.dispatch_id":     {Description: "Active or completed dispatch ID observed on this member."},
			"members.<key>.epoch":           {Description: "Observed dispatch execution epoch."},
			"members.<key>.base":            {Description: "Observed base commit SHA for the member."},
			"members.<key>.delivery_commit": {Description: "Observed delivery commit SHA for the member."},
		})
	case "coordinator recover":
		return command.BuildSchema(name, reflect.TypeFor[board.CoordinatorRecover](), map[string]command.SchemaFieldMeta{
			"group_id":          {Required: true, Description: "Task group ID containing the blocked member."},
			"member":            {Required: true, Description: "Task ID of the blocked group member to recover."},
			"expected_revision": {Required: true, Description: "Expected coordinator checkpoint revision."},
			"expected_epoch":    {Required: true, Description: "Expected coordinator epoch."},
			"decision":          {Required: true, Description: "User decision reference authorizing recovery of the blocked member."},
			"reason":            {Required: true, Description: "Explanation for resetting the blocked member."},
		})
	case "coordinator remove-member":
		return command.BuildSchema(name, reflect.TypeFor[board.CoordinatorRemoveMember](), map[string]command.SchemaFieldMeta{
			"group_id":          {Required: true, Description: "Task group ID from which the member is removed."},
			"member":            {Required: true, Description: "Task ID of the unclaimed member to remove from the checkpoint."},
			"expected_revision": {Required: true, Description: "Expected coordinator checkpoint revision."},
			"expected_epoch":    {Required: true, Description: "Expected coordinator epoch."},
			"decision":          {Required: true, Description: "User decision reference authorizing member removal."},
			"reason":            {Required: true, Description: "Explanation for removing the member."},
		})
	case "coordinator release":
		return command.BuildSchema(name, reflect.TypeFor[api.GroupRelease](), map[string]command.SchemaFieldMeta{
			"group_id": {Required: true, Description: "Task group ID whose coordinator lease is released permanently."},
			"reason":   {Required: true, Description: "Explanation for releasing the coordinator execution."},
			"decision": {Required: true, Description: "User decision reference or completion basis authorizing release."},
		})
	case "coordinator integrate":
		return command.BuildSchema(name, reflect.TypeFor[remote.IntegrationOptions](), map[string]command.SchemaFieldMeta{
			"operation_id": {Required: true, Description: "Unique operation ID for idempotent integration publication."},
			"purpose":      {Required: true, Values: []string{"assemble", "deliver"}, Description: "Integration purpose: assemble onto a group branch or deliver to the target branch."},
			"target_ref":   {Required: true, Description: "Full target Git ref (for example refs/heads/v2 or refs/heads/group/<group-id>)."},
			"commit":       {Required: true, Description: "Full 40-character SHA of the verified commit to integrate."},
			"group_id":     {Description: "Task group ID when integrating a task group."},
			"task_id":      {Description: "Task ID when delivering a standalone card."},
			"contributors": {Description: "Contributing member task IDs for group assembly or delivery."},
			"via_commit":   {Description: "Full 40-character SHA of the verified merge/rebase candidate commit when fast-forward is not direct."},
			"decision":     {Required: true, Description: "Authorization basis or decision reference for this integration."},
		})
	case "notify", "resume":
		docs := map[string]command.SchemaFieldMeta{}
		addDispatchEvidenceDocs(docs, "")
		return command.BuildSchema(name, reflect.TypeFor[board.DispatchEvidence](), docs)
	default:
		return command.SchemaDocument{}, fmt.Errorf("unknown schema %q", name)
	}
}

func PrintSchema(name string) int {
	doc, err := LaunchSchemaDocument(name)
	if err != nil {
		return command.Fail(err)
	}
	return command.PrintSchema(doc)
}
