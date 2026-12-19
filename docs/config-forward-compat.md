# Configuration written by a newer version

A user can move back to an older Kander for a while after a newer one has written the configuration. The configuration files must stay readable then, and the older version must not erase what it does not know when it saves. This page defines how the validator treats such content. It covers the scope `config.json` (or the file `KANDER_CONFIG` names) and the project overlay `.kander-config.json`.

## What Is Ignored

- **An unknown key**, at any object level: the top level, the sections (`models`, `tui`, `rules`, `git`, `issue`, `server`, `project`, `reviewers`, `review_stages`, `kanban_agents`), an agent or a role inside `models.*`, and a field inside `agents.<name>` (`AgentHostSettings`). The key has no effect: it never reaches an argument list, an environment variable, or a path. `schema_version` and `welcome_complete` keep their rules, and the overlay keys it forbids (`overlayForbiddenKeys`) still fail the load.
- **A `models.*` entry for an agent this version does not know**, for example `models.kanban.future-agent` that a newer release writes for its new built-in agent.
- **Retired inline agent definition keys under `agents.<name>`.** The 13 top-level Schema v1 inline agent protocol keys (`schema_version`, `dialect`, `path`, `process_name`, `args`, `session`, `prompt_delivery`, `review`, `exit_command`, `rename_command`, `rename_delivery`, `program_status`, `session_settings`) are recognized separately from unknown future keys (`IgnoredLegacyAgentField` vs. `IgnoredField`). They remain `config_ignored` notices (and `info` lines in `kander doctor`, with one aggregated migration hint) and are preserved unchanged on `Save`/`Update`/`Repair` for rollback safety until the user explicitly removes them with `kander agent migrate --clean-config`. Any key under `agents.<name>` outside `AgentHostSettings` and this 13-key retired set stays an ordinary unknown future key (`IgnoredField`) and is never removed by `kander agent migrate`.
- **Misplaced host-local keys under `agents.<name>`.** `config.json` and `.kander-config.json` store only host-local switches (`AgentHostSettings`: `config_dir` for built-in legacy cleanup relocation, and `executor_code_mode` for built-in `claude`), while agent protocol definitions live in standalone Schema v2 JSON files under `~/.local/share/kander/agents/<name>.json` ([Agent Definitions](agent-definitions.md)). Putting `config_dir` on a non-built-in name or `executor_code_mode` on an entry other than `claude` has no effect, is reported with its JSON path, and is written back on save; a wrong type (such as a non-boolean `executor_code_mode`) still fails the load. Any unknown key under `agents.<name>` (including keys from a newer version) is ignored, reported as `config_ignored`, and preserved on save.

Legacy keys this version still folds or retires (`PM`, `QA`, `CSA`, `Hacker`, the flat `reviewers` and `review_stages` forms, the two-scale execution keys `kanban_agents.large` / `kanban_agents.small` and `models.kanban.<agent>.large_*` / `small_*`, `models.kanban.<agent>.model`, the retired `install_rules` / `agents.<name>.install_rules` keys regardless of type or agent name, and the retired top-level `rules` key of the rule module switches with any value, in the scope file and in the project overlay) are known legacy keys. They are rewritten or dropped on save and repair and never appear in the ignored list. For `config.json`, the first run of the new version (version refresh `RefreshForVersion` → `repairConfig` → `config.Repair`), `kander install`, and `kander doctor` rewrite legacy two-scale execution keys into the four-tier keys (`routine`, `standard`, `hard`, `frontier`), initialize missing `orchestrator_agent` and `models.orchestrator.<agent>` entries once from the resolved `hard` settings (preserving explicit empty strings, unknown keys, and unknown agent entries), and leave a `config.json.bak.<time>` backup next to the file. A project overlay `.kander-config.json` with legacy execution keys folds on load and rewrites to four-tier keys when saved from the Options panel's Project tab; for an older project overlay that overrode `hard` without explicit orchestrator keys, one-time project migration copies only the needed `orchestrator_agent` / `models.orchestrator.<agent>` overrides into that project's `.kander-config.json` (with a backup, leaving overlays without `hard` overrides untouched so they keep inheriting global settings, and recording completion in the host-local migration ledger so later `hard` edits or restored defaults do not re-derive orchestrator settings). When an older Kander binary reads a rewritten configuration that holds only the four-tier keys or the new orchestrator keys, it ignores those unknown keys (preserving them on save) and falls back to its own defaults; users who roll back can restore the `.bak.<time>` copy. Every rule module now applies, so a `rules` value has no effect.

## What Is Downgraded

`kanban_agent`, `kanban_agents.<tier>`, `chat_agent`, `orchestrator_agent`, and `reviewers.<scale>.<role>` accept any well-formed agent name (`ValidAgentName`). A name that is not in the loaded agent registry (embedded or global `~/.local/share/kander/agents/`) loads and stays as written. The role fails only when it is used: `start`, `resume`, `orchestrate`, Chat, and `review` report that the agent is unavailable. A malformed name still fails the load.

## What Stays Strict

- The embedded and global standalone agent definitions (`~/.local/share/kander/agents/<name>.json`), the user terminal definitions, the board and card data, and review results reject unknown fields strictly.
- An invalid value of a known field (wrong type, bad format, out of range) fails the load as before. This includes every enumerated value: `launcher`, `tui.theme*`, `git.branch_mode`, `issue.result_on_done`, `review_stages` values, `language`, and `agent_language`.
- A misspelled key is now ignored instead of rejected. It shows up only in the warnings below. This is the accepted cost of forward compatibility.

## Where It Is Reported

- `kander doctor` lists each ignored key with its JSON path (and the overlay file when the key came from there), each misplaced `agents.<name>` host-local field (as a warning), and each role that names an unknown agent. These lines are reports, not problems to repair: they never make `doctor` unhealthy, and the repair never rewrites them. (Invalid standalone agent definition files under `~/.local/share/kander/agents/` are reported separately in the environment section and do mark `doctor` unhealthy.)
- `kander config` prints the same notices on stderr; with `--json` they are the `notices` of the result object and stderr stays empty (see "Version 2" below). Stdout is what the known settings alone produce.

## Saving

`internal/config` keeps what it ignored (`Config.Ignored`, never serialized from the struct) and writes it back on every write of the scope file:

- `Save`, `SaveIfUnchanged`, `Update`, `UpdateAt`, `SetLanguageIfPresent`, and `Repair` read the file inside the write lock, find the ignored items in that content, and place each one back at its JSON path in the new document, after the keys Kander writes. The base is the scope file only, so overlay content never enters `config.json`.
- An ignored item is placed only where its parent object exists in the new document, so a section the user removed does not return. Parents that exist only for the kept content are created: the `agents` object, an `agents.<name>` entry, and a section of an entry that the encoding left out (because it was cleared, or held only unknown keys), the `server` and `project` sections (the encoding omits them while their known keys are empty), and the legacy role object of `models.review_roles` that holds only unknown fields. When the new document already holds the key, the current value wins.
- A legacy review role key (`PM`, `QA`, `CSA`, `Hacker`) is folded into its current role as before. What remains under the legacy key is only the fields this version does not know, which stay at their own path; the current role keeps its own unknown fields.
- `Repair` repairs the known settings only. It keeps unknown keys, misplaced host-local keys, and role references to unknown agents, and a valid file that holds only such content is not rewritten.
- The project policy ([Project policy](project-policy.md)) is a layer of the loaded configuration only. Every write above starts from the file's own content, and `Save` refuses a configuration that holds overlay or policy values (`config.save_layered_config`), so neither ever enters `config.json` or `.kander-config.json`. A key of a cached policy that this version does not know is ignored with a `project_policy_ignored` notice that names its JSON path; the retired `rules` key of a policy that an earlier version wrote is dropped without a notice.
- The overlay write is sparse and works on the overlay's own map, which now keeps unknown keys. Options edits the keys it owns and leaves the others in place.
- In the Options panel a role that names an unknown agent shows that name as its current value, and a `kanban_agent` that names an unknown agent is shown as a note on the execution page; saving without editing that field keeps it, also before the first-run welcome completes (the preparation that picks installed agents for missing roles leaves such a role alone). After a save of the Global tab the Project tab works from the document that was written, so restoring a page keeps the overlay's models of a built-in agent the scope made unusable. Editing the `hard` tier rewrites the legacy `kanban_agent` mirror only while it names a known agent equal to the replaced value.

## Limits

Releases up to 1.5.0 validate strictly. The rollback target must be a release that contains this behavior; the change does not alter versions already published.

## Version 2

The v2 branch adds the `server` and `project` sections and the client-server runtime. The rules above apply to them as follows.

### The `server` and `project` sections

- An unknown key inside `server` (known: `url`) or `project` (known: `name`) is ignored, reported by its JSON path (`server.token`), and kept on save, in the scope `config.json` and in the project overlay. A section that holds nothing but unknown keys loads like an absent section and is written back with its keys.
- The known values stay strict: a `server.url` that is not an `http` or `https` URL, and a `project.name` that breaks the project name rule, fail the load as before.
- `Repair` keeps a valid `server.url` and `project.name` of the scope `config.json` and drops only the one value that is invalid, so `kander doctor` never removes a binding written there.
- `kander init` writes `server.url` and `project.name` into the project overlay through the same sparse write as Options, so the unknown keys of the overlay stay in the file.
- The `overlayAllowedKeys` list of v2 is gone: an unknown overlay key no longer fails the merge (`config.overlay_has_unknown_keys`), as in version 1. The overlay keys it forbids still fail.

### Notices with `--json`

`kander config --json` puts what it ignores into the `notices` of its result object, one notice per item, and writes nothing to stderr (see [JSON output](json-output.md)):

| Code | Item |
| --- | --- |
| `config_ignored` | each ignored item: an unknown key, a retired Schema v1 inline `agents.<name>` field, a misplaced `agents.<name>` host-local field, or a `models.*` entry for an agent this version does not know |
| `agent_unusable` | each role (`kanban_agent`, `kanban_agents.<tier>`, `chat_agent`, `orchestrator_agent`, `reviewers.<scale>.<role>`) that names an agent not present in the loaded registry |

The `agent_warning` notice of an agent whose session mode is `none` is unchanged and comes from the shown configuration. The notices name the role and the agent, and the files keep what they hold. `kander doctor --json` lists the same items in `lines` (`info` for an ignored key, `warn` for an unusable entry and for an unknown role reference), and they never set `healthy` to false.

Apart from the `notices` field, the object equals the one of the **reference configuration** of the same layers, and the text output equals the text output of it. The notices come from the configuration as `Load` returns it (`Config.Ignored`, `UnknownAgentRefs`), the output from the reference configuration below.

### The reference configuration

`kander config` reads the scope file and the project overlay (the two *layers*) once (`config.LoadWithDisplay`). The loaded configuration is what `Load` returns from that read; the shown one is the *reference configuration*: the result of the same loader (`validateLayers`, the merge, the defaults and the ignored-key rules shared with `Load` and the Options preview) on the same layers, with the content this version ignores taken out. Nothing is read again: the same read gives the saved language of the output, and the display code writes nothing. The read is the one of `Load`, so it keeps `Load`'s behavior of removing a `.kander-config.json` that holds no overrides.

What "taken out" means is fixed by three rules, each applied to every layer on its own. The loader already ignores unknown keys, so no other key is removed; an unknown key that stays in a layer has no effect on the result.

1. **A role key that names an agent not present in the loaded registry** (embedded or global `~/.local/share/kander/agents/`) is absent from the layer that holds it, so the other layer or the default decides the role. This covers `kanban_agents.<tier>` (and legacy `large`/`small` before folding), `chat_agent`, `orchestrator_agent`, the overlay's `kanban_agent`, and every `reviewers` role, a legacy one under its own name (`PM`, `QA`, `CSA`, `Hacker`) before the legacy keys fold into `PMQA` and `Security`; a flat legacy `reviewers` object is read as the two-scale object the merge reads. The scope file requires `kanban_agent`, so there the default agent stands in for an unknown one.
2. **Unknown or misplaced keys inside `agents.<name>` (`AgentHostSettings`)** are taken out of the entry of the layer. An entry that was not empty and has nothing left after stripping unknown/misplaced host-local keys is absent from the layer. An entry that the layer wrote as `{}` is a declaration and stays.
3. **A section the loader requires keys of (`tui`)** is absent from both layers when neither layer holds one of its keys.

A layer is touched only where it holds the removed key; the other layer keeps its own values. Each rule runs once, in this order. The display code has no retry, no trial validation and no repetition until nothing is left.

What the rules give for the cases that need a decision:

- **(a) Removing leaves an object empty.** The object stays as `{}` where the loader accepts it empty: `kanban_agents`, `agents`, `reviewers` (the scope file requires it) and `reviewers.<scale>`. Example: the scope has `reviewers: {"PM": "futureagent"}`; the reference has `reviewers: {}` and every role takes the default agent.
- **(b) An object holds only unknown content.** The loader's own result stands. `tui` becomes the default section (rule 3), `server` and `project` are zero values and are omitted, and `reviewers.large` with only an unknown role has the default roles. Example: the scope has `tui: {"future": 1}`; the output shows the default `tui`.
- **(c) One layer declares an empty object, another holds unknown content at the same path.** The declaration stays when the loader accepts the object empty, and the unknown content is taken out of its own layer. Example: the scope has `agents.codex: {}` and the overlay has `agents.codex: {"future_key": 1}`; the output shows `"codex":{}`. When the loader requires keys of the section (rule 3), nothing stays: the scope has `tui: {"future": 1}` and the overlay has `tui: {}`; neither layer has a `tui` in the reference, and the output shows the default.
- **(d) An `agents.<name>` entry of a layer holds only unknown or misplaced host-local keys.** The entry is absent from that layer, and the same name in another layer is untouched (rule 2). Example: the scope has `agents: {"codex": {"future_key": 1}}` and nothing else; the output has no `codex` entry.
- **(e) The scope file's required `kanban_agent` names an unknown agent.** The default agent stands in for it (rule 1). The overlay's key is absent instead, so the scope's value shows. Example: the scope has `kanban_agent: "futureagent"` and no `kanban_agents`; the output shows the default agent (`codex`) for `kanban_agent` and both scales. With the overlay's `kanban_agent: "futureagent"` instead, the output shows the scope's `kanban_agent`.
- **(f) A legacy reviewer role names an unknown agent.** The key is removed under its own name, and the remaining legacy keys fold as usual. Example: the scope has `reviewers: {"PM": "futureagent", "QA": "codex"}`; the reference has `reviewers: {"QA": "codex"}`, so `PMQA` is `codex`.

The property is tested on generated combinations (`TestDisplayEqualsTheReferenceConfiguration`): every kind of newer content (the keys of every known section, the `server` and `project` keys, the `models.*` entries of unknown agents, misplaced or unknown `agents.<name>` host-local keys, and every role reference) in the scope file, in the overlay and in both. The reference documents of each combination are written by the test's tables from these rules, never by the display code.

### Startup logs of the server and the worker

A server or worker runs for hours and would otherwise drop the settings of a newer version without a trace. Each of them writes one `WARN` log line per ignored item (`Config.Ignored`) when it starts, with the fields `path` and `kind` and never the value, which may be a sensitive setting of a newer version. Unknown agent references are not in that list.

- **Server.** `kander server start --foreground` writes the lines after its logger exists and before it serves. `kander server start` without `--foreground` runs that path in its child process, so the lines are in `server.log` once and the parent writes none. With `--json` the lines of this phase are `server_log` notices, as every other line before the server can serve.
- **Worker.** `kander worker` reads the scope configuration once at startup and never a project overlay: it runs in the client home, which can sit below a repository or a directory that holds one, and an overlay that does not load must not hide the ignored settings of the scope. A configuration that cannot be loaded is logged as one warning and the worker starts anyway.

### Deployment

Releases of version 1 before 1.5.1 are strict. A v1.5.0 or older client rejects a `.kander-config.json` that holds `server` or `project` (`config.overlay_has_unknown_keys`), and saving its `config.json` removes the two sections. Every version 1 client that reads or writes the configuration a v2 client uses must be v1.5.1 or newer.
