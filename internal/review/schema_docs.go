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
		"drop_batches", "release_obligation", "release_obligation.task_ids",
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

	mapLegacy := map[string]schemaMeta{
		"run_id":                                     {required: true, description: "Review run ID of the legacy unstructured report being mapped."},
		"report_hash":                                {required: true, description: "SHA-256 hex digest of the stored review report."},
		"author":                                     {required: true, description: "Identity attesting the mapping."},
		"basis":                                      {required: true, description: "Explanation and basis for mapping the legacy report."},
		"complete":                                   {required: true, values: "true", description: "Attestation that every finding in the legacy report is mapped."},
		"findings":                                   {required: true, description: "Structured findings mapped from the legacy report."},
		"findings.FINDINGS":                          {required: true, description: "Blocking, high, and medium findings mapped from the report."},
		"findings.FINDINGS[].id":                     {required: true, description: "Unique finding identifier within the run."},
		"findings.FINDINGS[].tier":                   {required: true, values: "blocking | high | medium", description: "Severity tier of the finding."},
		"findings.FINDINGS[].text":                   {required: true, description: "Summary text of the finding."},
		"findings.FINDINGS[].evidence":               {required: true, description: "Evidence or file/line reference supporting the finding."},
		"findings.FINDINGS[].mechanical":             {values: "documentation | dead-code | redundant-test", description: "Optional mechanical category when applicable."},
		"findings.FINDINGS[].lineage":                {description: "Optional link to a predecessor finding in an earlier run."},
		"findings.FINDINGS[].lineage.run_id":         {required: true, description: "Predecessor review run ID."},
		"findings.FINDINGS[].lineage.finding_id":     {required: true, description: "Finding identifier in the predecessor run."},
		"findings.NON_BLOCKING":                      {required: true, description: "Low, recommend, and suggest findings mapped from the report."},
		"findings.NON_BLOCKING[].id":                 {required: true, description: "Unique non-blocking finding identifier within the run."},
		"findings.NON_BLOCKING[].tier":               {required: true, values: "low | recommend | suggest", description: "Severity tier of the non-blocking finding."},
		"findings.NON_BLOCKING[].text":               {required: true, description: "Summary text of the non-blocking finding."},
		"findings.NON_BLOCKING[].evidence":           {required: true, description: "Evidence or file/line reference supporting the non-blocking finding."},
		"findings.NON_BLOCKING[].mechanical":         {values: "omit", description: "Must be omitted for non-blocking findings."},
		"findings.NON_BLOCKING[].lineage":            {description: "Optional link to a predecessor finding in an earlier run."},
		"findings.NON_BLOCKING[].lineage.run_id":     {required: true, description: "Predecessor review run ID."},
		"findings.NON_BLOCKING[].lineage.finding_id": {required: true, description: "Finding identifier in the predecessor run."},
		"locations":                                  {required: true, description: "Line-range citations locating each mapped finding in the report."},
		"locations[].finding_id":                     {required: true, description: "Finding identifier referenced by this location."},
		"locations[].start_line":                     {required: true, description: "1-based starting line number in the report."},
		"locations[].end_line":                       {required: true, description: "1-based ending line number in the report."},
		"locations[].quote":                          {required: true, description: "Verbatim excerpt from the cited line range."},
		"recorded_at":                                {description: "Optional RFC 3339 timestamp; server assigns when omitted."},
	}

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
	for cmdName, fields := range docs {
		for path, meta := range fields {
			meta.textID = schemaTextID(cmdName, path)
			fields[path] = meta
		}
	}
	docs["map-legacy"] = mapLegacy
	docs["dispose"] = map[string]schemaMeta{}
	for _, field := range []string{
		"finding_id", "status", "ground", "basis", "fix_commit", "verification", "mechanical",
		"waiver", "waiver.policy", "waiver.decision", "waiver.sent_at", "waiver.timeout_at",
	} {
		meta := disposition[field]
		meta.values = strings.TrimSuffix(meta.values, " | withdrawn")
		docs["dispose"]["[]."+field] = meta
	}
	return docs
}

func req(values string) schemaMeta { return schemaMeta{required: true, values: values} }
func opt(values string) schemaMeta { return schemaMeta{values: values} }

func schemaTextID(command, path string) string {
	path = strings.NewReplacer("[]", ".item", "<key>", "key").Replace(path)
	return "review.schema." + command + "." + path
}
