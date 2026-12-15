package review

import "strings"

func addOpt(m map[string]schemaMeta, keys ...string) {
	for _, k := range keys {
		m[k] = opt("")
	}
}

func addReq(m map[string]schemaMeta, keys ...string) {
	for _, k := range keys {
		m[k] = req("")
	}
}

func addDeliveryStatsDocs(m map[string]schemaMeta, prefix string) {
	m[prefix] = opt("")
	m[prefix+".schema"] = opt("1")
	for _, field := range []string{
		"base", "target", "changed_files", "markdown_files",
		"generated_files", "counted_files", "added_lines", "deleted_lines",
	} {
		m[prefix+"."+field] = opt("")
	}
}

func addResolveBatchRequestDocs(m map[string]schemaMeta, prefix string) {
	addOpt(m, prefix, prefix+".batch_id", prefix+".covering_batch_id", prefix+".findings")
	m[prefix+".findings[].status"] = opt("fixed | deferred | rejected")
	for _, field := range []string{"run_id", "finding_id", "basis", "fix_commit", "verification", "decision"} {
		m[prefix+".findings[]."+field] = opt("")
	}
}

func addBatchDocs(m map[string]schemaMeta, prefix string, required bool) {
	mark := opt
	if required {
		mark = req
	}
	for _, field := range []string{"batch_id", "task_ids", "base", "target_commit", "requirements"} {
		m[prefix+"."+field] = mark("")
	}
	addOpt(m, prefix+".previous_batch_id", prefix+".requirement_decisions")
	addDeliveryStatsDocs(m, prefix+".delivery_stats")
}

func addFindingListDocs(m map[string]schemaMeta, prefix, tierValues, mechValues string) {
	addReq(m, prefix, prefix+"[].id", prefix+"[].text", prefix+"[].evidence", prefix+"[].lineage.run_id", prefix+"[].lineage.finding_id")
	m[prefix+"[].tier"] = req(tierValues)
	m[prefix+"[].mechanical"] = opt(mechValues)
	m[prefix+"[].lineage"] = opt("")
}

func evidenceSchemaDocs() map[string]map[string]schemaMeta {
	plan := map[string]schemaMeta{
		"sealed": opt("true | false"),
		"schema": req("1"),
	}
	addReq(plan, "plan_id", "author", "basis", "cwd", "task_ids", "batches")
	addOpt(plan,
		"revision", "report_language", "cycles", "cycle_batch_from",
		"drop_obligations", "drop_obligations[].batch_id", "drop_obligations[].from_batch",
		"drop_obligations[].roles", "drop_obligations[].task_ids", "dropped_roles",
		"resolved_batches", "resolved_batches[].author", "resolved_batches[].basis",
		"resolved_batches[].batch_revision", "resolved_batches[].runs",
		"resolved_batches[].runs[].run_id", "resolved_batches[].runs[].report_hash",
		"resolved_batches[].git", "resolved_batches[].git.cwd", "resolved_batches[].git.verified_at",
		"resolved_batches[].git.edges", "resolved_batches[].git.edges[].ancestor",
		"resolved_batches[].git.edges[].descendant", "resolved_batches[].recorded_at",
		"recorded_at", "policy_revision",
	)
	addResolveBatchRequestDocs(plan, "resolved_batches[].request")
	addBatchDocs(plan, "batches[]", true)

	extendPlan := map[string]schemaMeta{
		"release_obligation.kind": opt("dropped | recovery"),
		"seal":                    opt("true | false"),
	}
	addReq(extendPlan, "plan_id", "expected_revision", "author", "basis")
	addOpt(extendPlan,
		"rebind_cycles", "sync_targets", "retarget_batches",
		"retarget_batches.<key>.previous_base", "retarget_batches.<key>.previous_target",
		"retarget_batches.<key>.base", "retarget_batches.<key>.target",
		"add_members", "drop_batches", "release_obligation", "release_obligation.task_ids",
		"decision", "batch", "policy_revision",
	)
	addResolveBatchRequestDocs(extendPlan, "resolve_batch")
	addBatchDocs(extendPlan, "batch", false)

	interpret := map[string]schemaMeta{"complete": req("true")}
	addReq(interpret,
		"run_id", "report_hash", "author", "basis", "findings",
		"locations[].finding_id", "locations[].start_line", "locations[].end_line", "locations[].quote",
		"no_findings.start_line", "no_findings.end_line", "no_findings.quote",
	)
	addOpt(interpret, "locations", "no_findings", "recorded_at")
	addFindingListDocs(interpret, "findings.FINDINGS", "blocking | high | medium", "documentation | dead-code | redundant-test")
	addFindingListDocs(interpret, "findings.NON_BLOCKING", "low | recommend | suggest", "omit")

	abandon := map[string]schemaMeta{}
	addReq(abandon, "run_id", "decision", "reason")

	assign := map[string]schemaMeta{}
	addReq(assign, "run_id", "batch_id", "author", "basis", "items")
	addOpt(assign, "owners", "recorded_at")

	disposition := map[string]schemaMeta{
		"status":        req("confirmed | fixed | rejected | unverifiable | waived | deferred | withdrawn"),
		"ground":        opt("factual | scope"),
		"mechanical":    opt("documentation | dead-code | redundant-test"),
		"waiver.policy": opt("accepted-risk"),
	}
	addReq(disposition, "record_id", "run_id", "finding_id", "batch_id", "task_id", "author", "report_hash", "original", "basis")
	addOpt(disposition,
		"authorization", "authorization.dispatch_id", "authorization.epoch",
		"submitted_revision", "previous_record_id", "recorded_at", "fix_commit", "verification",
		"waiver", "waiver.decision", "waiver.sent_at", "waiver.timeout_at",
		"withdrawal", "withdrawal.exclusion_id", "withdrawal.decision",
	)

	advance := map[string]schemaMeta{}
	addReq(advance, "batch_id", "expected_revision", "advance", "advance.previous_target", "advance.target", "advance.reason", "advance.deliveries")
	addOpt(advance, "advance.foreign_commits")

	closeDoc := map[string]schemaMeta{
		"mechanical[].category": opt("documentation | dead-code | redundant-test"),
	}
	addReq(closeDoc, "batch_id", "expected_revision", "view_hash", "author", "roles", "roles.<key>.run_id", "roles.<key>.passed_at", "roles.<key>.basis")
	addOpt(closeDoc,
		"mechanical", "mechanical[].record_id", "mechanical[].finding", "mechanical[].finding.run_id",
		"mechanical[].finding.finding_id", "mechanical[].task_id", "mechanical[].author",
		"mechanical[].reported_category", "mechanical[].report_hash", "mechanical[].fix_commit",
		"mechanical[].basis", "mechanical[].facts", "mechanical[].paths", "mechanical[].diff_hash",
		"resolved_failures", "superseded_runs", "superseded_runs.<key>.replacement",
		"superseded_runs.<key>.basis", "superseded_runs.<key>.decision",
		"opinions", "opinions[].author", "opinions[].basis", "opinions[].finding",
		"opinions[].finding.run_id", "opinions[].finding.finding_id",
	)

	docs := map[string]map[string]schemaMeta{
		"plan":        plan,
		"extend-plan": extendPlan,
		"interpret":   interpret,
		"abandon":     abandon,
		"assign":      assign,
		"disposition": disposition,
		"advance":     advance,
		"close":       closeDoc,
	}
	for command, fields := range docs {
		for path, meta := range fields {
			meta.textID = schemaTextID(command, path)
			fields[path] = meta
		}
	}
	return docs
}

func req(values string) schemaMeta { return schemaMeta{required: true, values: values} }
func opt(values string) schemaMeta { return schemaMeta{values: values} }

func schemaTextID(command, path string) string {
	path = strings.NewReplacer("[]", ".item", "<key>", "key").Replace(path)
	return "review.schema." + command + "." + path
}
