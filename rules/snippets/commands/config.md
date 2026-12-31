# kander config

## Purpose and users

Prints the merged effective configuration of the current scope. Every agent runs `kander config --json --brief` at session start per `KANDER-AGENTS.md` "Every Session" and before each round of Kander work.

## Syntax

```text
kander config [--brief]
```

## Arguments

- `--brief`: print only the keys that the workflow rules read, and merge the notices of one `code` into one.

## Examples

```text
# Print the keys that the workflow rules read
kander config --json --brief

# Print the effective configuration as JSON
kander config --json

# Print the effective configuration as text
kander config
```

## Preconditions

- A readable configuration for the current scope. When reading or validating it fails, stop the affected Kander operations and report; never guess switch values.

## Effects

- Read-only.

## Task sessions

`auto_dismiss` is a boolean. It defaults to `true` and accepts a project override. The execution host applies it when launching a task agent. Set it to `false` to keep newly launched task sessions open after completion. Changing it leaves existing sessions unchanged. See `snippets/commands/dismiss.md`.

## Combined review settings

`combined_review.large` and `combined_review.small` hold independent `agent`, `model`, and `effort` settings for `PMQA+Security` and, in combined mode, single-role runs of `PMQA` or `Security`. A configured group needs an Agent. Empty or omitted models and efforts inherit the selected Agent's review values. A project overlay can inherit or override the group. Changing its Agent drops inherited model and effort values bound to the previous Agent. The first switch to Combined in Options saves the displayed selection as independent settings. An absent combined group leaves legacy combined invocations on the separate Agents and the PMQA model and effort. See `snippets/review-run.md` "Combined Review".

## Project policy

The server keeps one project policy per project (`snippets/commands/project.md`): `git.branch_mode`, `review_stages`, `agent_language`, and `issue.result_on_done`. `kander config` never asks the server for it. It reads the local policy cache that the last command that opened the project wrote, keyed by the server and the project.

- With a valid cache of a policy whose revision is above 0, those four values in the output are the cached policy values, whatever `config.json` and `.kander-config.json` say, and `project_policy` is `{"epoch": "...", "revision": N, "source": "server_cache"}`.
- Otherwise the four values are the local ones and `project_policy.source` is `local`, with one notice: `project_policy_cache_missing` when no cache exists yet, `project_policy_unset` when the server answered that the project has no policy (run `kander project policy init`), and `project_policy_cache_invalid` when the cache cannot be read or does not validate. The next command that opens the project replaces an invalid cache. A checkout without a project binding has `project_policy` `{"revision": 0, "source": "local"}` and no notice.
- A key of the cached policy that this version does not know (a key of a newer version, for example) is ignored with a `project_policy_ignored` notice. The retired `rules` key of a policy that an earlier version wrote is dropped without a notice.
- Each value of `config.json` or `.kander-config.json` that the policy replaces with another value is one `project_policy_override` notice: the JSON path, the file, the file value, and the policy value. The files are not changed, and no command writes a policy value into them.

## Output

- Without `--json`: the summary lines plus, when a project `.kander-config.json` exists, that file's absolute path.
- Without `--json`, the same remarks are one line each on stderr; stdout is the configuration without that content: a built-in agent an unusable `agents` entry took out of service shows with its models, and a role that names an unknown agent shows the value it has when the key is absent.
- Without `--json`, for a bound project: the server URL and project name in force, and the project's board path on the server host. The same request supplies the repository binding line: `origin`, `local`, `unbound`, or `unavailable` when the lookup fails. The path comes from one read-only request to the bound server, bounded to 3 seconds; it prints as unavailable when the server cannot answer or the project is unbound or unregistered, and never changes the exit code.
- Without `--json`: a project policy line that says where the four project policy values come from (see "Project policy" below).
- With `--json`: one object, the merged effective configuration, and no server request. Among other keys it holds `issue.result_on_done` (`auto`, `ask`, or `off`; `auto` when missing), the completion handoff mode of `KANDER-ISSUE-RULES.md` "Completion Handoff", `agents.claude.executor_code_mode` (`false` when missing), the Code Mode switch of the claude executors this host starts, and the top-level object `project_policy` (see "Project policy" below). Remarks are `notices`: `agent_warning` for an agent warning, `config_ignored` for each setting this version ignores (an unknown key, a `models.*` entry of an unknown agent), `agent_unusable` for each `agents` entry it cannot use and each role that names an agent it does not know, and the project policy remarks below. Stderr stays empty.
- With `--brief`: only `language`, `agent_language`, `launcher`, `git`, `issue`, `kanban_agents`, `reviewers`, `review_stages`, `review_mode`, `combined_review`, and `project_policy`, as summary lines or, with `--json`, as an object with these keys. Each notice `code` appears at most once; the message of a merged one gives the number of further notices. No server request.

## Rejections

- An unknown option is a usage error.
