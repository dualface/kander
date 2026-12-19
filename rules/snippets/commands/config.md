# kander config

## Purpose and users

Prints the merged effective configuration of the current scope. Every agent runs `kander config --json` at session start per `KANDER-AGENTS.md` "Every Session" and before each round of Kander work.

## Syntax

```text
kander config
```

## Arguments

None.

## Examples

```text
# Print the effective configuration as JSON
kander config --json

# Print the effective configuration as text
kander config
```

## Preconditions

- A readable configuration for the current scope. When reading or validating it fails, stop the affected Kander operations and report; never guess switch values.

## Effects

- Read-only.

## Combined review settings

`combined_review.large` and `combined_review.small` hold independent `agent`, `model`, and `effort` settings for the `PMQA+Security` invocation. A configured group needs an Agent. Empty or omitted models and efforts inherit the selected Agent's review values. A project overlay can inherit or override the group. Changing its Agent drops inherited model and effort values bound to the previous Agent. The first switch to Combined in Options saves the displayed selection as independent settings. An absent combined group leaves legacy combined invocations on the separate Agents and the PMQA model and effort. See `snippets/review-run.md` "Combined Review".

## Orchestrator settings

`orchestrator_agent` and `models.orchestrator.<agent>.{model,effort}` configure the agent, model, and supported reasoning effort for `kander orchestrate` independently from `kanban_agents.hard`, `chat_agent`, and reviewers. Upgrading from an older configuration copies the effective `hard` agent, model (including legacy `large` and shared `model` fallbacks), and supported reasoning effort once into persistent orchestrator settings for global `config.json` and for any older project overlay whose `hard` overrides changed orchestration; projects without such overrides keep inheriting global settings. After migration, changes to `hard` and orchestrator settings are independent, and restoring project defaults returns orchestrator settings to global inheritance.

## Project policy

The server keeps one project policy per project (`snippets/commands/policy.md`): `git.branch_mode`, `review_stages`, `agent_language`, and `issue.result_on_done`. `kander config` never asks the server for it. It reads the local policy cache that the last command that opened the project wrote, keyed by the server and the project.

- With a valid cache of a policy whose revision is above 0, those four values in the output are the cached policy values, whatever `config.json` and `.kander-config.json` say, and `project_policy` is `{"epoch": "...", "revision": N, "source": "server_cache"}`.
- Otherwise the four values are the local ones and `project_policy.source` is `local`, with one notice: `project_policy_cache_missing` when no cache exists yet, `project_policy_unset` when the server answered that the project has no policy (run `kander policy init`), and `project_policy_cache_invalid` when the cache cannot be read or does not validate. The next command that opens the project replaces an invalid cache. A checkout without a project binding has `project_policy` `{"revision": 0, "source": "local"}` and no notice.
- A key of the cached policy that this version does not know (a key of a newer version, for example) is ignored with a `project_policy_ignored` notice. The retired `rules` key of a policy that an earlier version wrote is dropped without a notice.
- Each value of `config.json` or `.kander-config.json` that the policy replaces with another value is one `project_policy_override` notice: the JSON path, the file, the file value, and the policy value. The files are not changed, and no command writes a policy value into them.

## Output

- Without `--json`: the summary lines plus, when a project `.kander-config.json` exists, that file's absolute path.
- Without `--json`, the same remarks are one line each on stderr; stdout is the configuration without that content: a built-in agent an unusable `agents` entry took out of service shows with its models, and a role that names an unknown agent shows the value it has when the key is absent.
- Without `--json`, for a bound project: the server URL and project name in force, and the project's board path on the server host. The same request supplies the repository binding line: `origin`, `local`, `unbound`, or `unavailable` when the lookup fails. The path comes from one read-only request to the bound server, bounded to 3 seconds; it prints as unavailable when the server cannot answer or the project is unbound or unregistered, and never changes the exit code.
- Without `--json`: a project policy line that says where the four project policy values come from (see "Project policy" below).
- With `--json`: one object, the merged effective configuration, and no server request. Among other keys it holds `issue.result_on_done` (`auto`, `ask`, or `off`; `auto` when missing), the completion handoff mode of `KANDER-ISSUE-RULES.md` "Completion Handoff", `agents.claude.executor_code_mode` (`false` when missing), the Code Mode switch of the claude executors this host starts, and the top-level object `project_policy` (see "Project policy" below). Remarks are `notices`: `agent_warning` for an agent warning, `config_ignored` for each setting this version ignores (an unknown key, a `models.*` entry of an unknown agent), `agent_unusable` for each `agents` entry it cannot use and each role that names an agent it does not know, and the project policy remarks below. Stderr stays empty.

## Rejections

- An unknown option is a usage error.
