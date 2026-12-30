# Commands

Read to `## Output`. Legacy groups: `snippets/legacy-group-conversion.md`.

`kander help --json [<command>]` (`--lang`, `--json`).

| Command | Purpose | Users | Contract |
|---|---|---|---|
| `server` | Administer | user | `snippets/commands/server.md` |
| `service` | Services | user | `snippets/commands/service.md` |
| `config` | Configuration | agents | `snippets/commands/config.md` |
| `doctor` | Repair | user | `snippets/commands/doctor.md` |
| `version` | Version | user | `snippets/commands/version.md` |
| `install` | Installer | user | `snippets/commands/install.md` |
| `migrate` | Migrate | user | `snippets/commands/migrate.md` |
| `uninstall` | Uninstall | user | `snippets/commands/uninstall.md` |
| `gc` | Reclaim | user | `snippets/commands/gc.md` |
| `terminal` | Launchers | user | `snippets/commands/terminal.md` |
| `agent` | Agents | user | `snippets/commands/agent.md` |
| `hook` | Hooks | user | `snippets/commands/hook.md` |
| `event` | Events | user/scripts | `snippets/commands/event.md` |
| `init` | Initialize | user | `snippets/commands/init.md` |
| `project` | Projects | user | `snippets/commands/project.md` |
| `host` | Hosts | user | `snippets/commands/host.md` |
| `order` | Orders | user | `snippets/commands/order.md` |
| `list` | Cards | creator/user | `snippets/commands/list.md` |
| `show` | Card/revision | executors | `snippets/commands/show.md` |
| `next` | Next | executor | `snippets/commands/next.md` |
| `new` | Create | creator | `snippets/commands/new.md` |
| `assign` | Assignment | user | `snippets/commands/assign.md` |
| `decision` | Decisions | user/leader | `snippets/commands/decision.md` |
| `residual` | Residuals | executor/triage/user/leader | `snippets/commands/residual.md` |
| `move` | Move | executor/creator | `snippets/commands/move.md` |
| `pick` | Pick | creator | `snippets/commands/pick.md` |
| `confirm` | Confirm | submitter | `snippets/commands/confirm.md` |
| `update` | Upgrade/publish | user/executor/creator | `snippets/commands/update.md` |
| `start` | Launch | creator | `snippets/commands/start.md` |
| `resume` | Resume | user | `snippets/commands/resume.md` |
| `notify` | Notification | user | `snippets/commands/notify.md` |
| `request` | Requests | executor | `snippets/commands/notify.md` "Request command" |
| `dismiss` | Dismiss | user | `snippets/commands/dismiss.md` |
| `check` | Validate | executor | `snippets/commands/check.md` |
| `guard-write` | Preflight | hooks | `snippets/commands/guard-write.md` |
| `subscribe` | Events | user | `snippets/commands/subscribe.md` |
| `review` | Evidence | agent | `snippets/commands/review.md` |
| `deliver` | Deliver | executor | `snippets/commands/deliver.md` |
| `issue` | Issues | user/issue | `snippets/commands/issue.md` |
| `web` | Web | user | `snippets/commands/web.md` |

Omits "Additional Syntax".

```text
kander config [--brief]
kander server start [--data DIR] [--listen ADDR] [--ttl D] [--renew D] [--foreground]
kander server stop
kander server restart
kander server status
kander server import [--data DIR] --project NAME [--git-remote GIT-URL] [--from V1-BOARD-DIR] [--skip-conflicts]
kander server export [--data DIR] --project NAME --out DIR [--state STATE]... [--include-meta] [--overwrite]
kander server maintain [--data DIR] --project NAME [--maintenance]
kander server maintain [--data DIR] --reset-events --maintenance
kander server gc [--data DIR] [--project NAME] [--dry-run] [--yes] [--older-than D] [--log-keep SIZE]
kander service install server [--listen ADDR] [--data DIR] [--ttl D] [--renew D]
kander service install worker
kander service uninstall <server|worker>
kander service status [server|worker]
kander doctor [--files]
kander version
kander install
kander migrate [--guide] [--scan <dir>] [--from <project-dir>]
kander uninstall [--yes]
kander gc [--dry-run] [--yes] [--older-than D] [--all-projects] [--client-only]
kander terminal list
kander terminal test <name> [--keep] [--skip-focus]
kander agent list
kander agent show [--builtin] <name>
kander agent check [--probe-discovery] <name>
kander agent migrate [--dry-run] [--yes] [--clean-config] [<name>]
kander hook list [--scope worker|server|all] [--data DIR]
kander hook show <name> [--scope worker|server] [--data DIR]
kander hook check [<name>] [--scope worker|server|all] [--data DIR]
kander hook test <name> [--scope worker|server] [--data DIR] [--event-file FILE | --type TYPE [--project NAME] [--task ID] [--state STATE] [--prev-state STATE]] [--fire]
kander hook test --schema
kander hook deliveries [<name>] [--scope worker|server|all] [--data DIR] [--status pending|running|retry_wait|succeeded|dead] [--limit N]
kander hook retry (<delivery-id> | --hook <name> --dead) [--scope worker|server] [--data DIR]
kander hook replay <name> (--event-id ID | --since TIME [--until TIME]) [--limit N] [--scope worker|server] [--server URL] [--data DIR]
kander hook reload [--scope worker|server|all] [--data DIR]
kander event list [--server <URL>] [--project <name-or-id>]... [--all-projects] [--type <pattern>]... [--task <task-id>] [--since <RFC3339>] [--until <RFC3339>] [--after-seq <N>] [--before-seq <N>] [--order <asc|desc>] [--limit <N>]
kander event tail [--server <URL>] [--project <name-or-id>]... [--all-projects] [--type <pattern>]... [--task <task-id>] [--cursor <epoch:seq>] [--since <RFC3339>] [--limit <N>] [--timeout <SECONDS>]
kander init [--server <URL>] [--project <name>] [--local] [project-path]
kander project list [--server <URL> | --data <DIR>]
kander project show [<name>] [--server <URL>]
kander project rename <new-name> [--server <URL>] [--project <old-name>] [--yes]
kander project rename --sync [--yes]
kander project rebind [--server <URL>] [--project <name>] [--remote <URL>|--local] [--update-origin] [--yes] [project-path]
kander project set-server <URL> [--expect-created-at <RFC3339>] [--yes]
kander project policy show
kander project policy init [--yes]
kander project policy set <key> <value>
kander host list
kander host forget <server-url> [--dry-run] [--yes] [--allow-non-kander]
kander order show <order-id>
kander order cancel <order-id>
kander list [--agent-status] [backlog|todo|working|handed_off|review|done|archived|trash]
kander show [--brief | --section <NAME>... | --document <relative-path>] <task-id>
kander next [--read] <task-id>
kander new [--large] [--difficulty <routine|standard|hard|frontier>] [--risk <low|medium|high|critical>] [--scale <S|M|L>] [--language <agent language>] <feature|bug|chore|research> <slug> <title...>
kander assign <task-id> [<assignee>] [--expect-revision <revision>]
kander decision record <task-id> --kind <human|leader> --file <JSON>
kander decision record --schema
kander decision list <task-id>
kander decision mode <task-id> <leader|assignee>
kander residual record <task-id> (--file <JSON> | --none)
kander residual list [--state open|decided|all] [--task <task-id>] [--category <category>]... [--source record|review] [--include-deferred]
kander residual show <item-id>
kander residual triage --file <JSON> (--proposal | --kind human | --kind leader --decision <reference>)
kander residual triage --accept-proposed (--kind human | --kind leader --decision <reference>) [--category <category>]... [--task <task-id>]
kander residual <record|triage> --schema
kander move <task-id> <backlog|todo|working|review|done|archived|trash> [--owner <agent> [--decision <reference>]] [--result <result>] [--reason <reason> --decision <reference>] [--duplicate-of <task-id>] [--expect-revision <revision>] [--delivery-commit <full-SHA>]
kander pick [task-id]
kander confirm <task-id> --expect-revision <revision>
kander update
kander update <task-id> --document <relative-path> --file <UTF8-input> --expect-revision <revision> [--contract-decision-file <UTF8-decision>]
kander start [--agent <configured-agent>] [--launcher <launcher>] [task-id]
kander start --host <host> [--agent <configured-agent>] [--launcher <launcher>] [--timeout SECONDS] <task-id>
kander start plan [--host <host>] [--agent <configured-agent>] [--launcher <launcher>] <task-id>...
kander start authorize [--host <host>] [--agent <configured-agent>] [--launcher <launcher>] --confirm DIGEST --by NAME --source user|leader --decision REF <task-id>...
kander start status <task-id>
kander start revoke <authorization-id> --reason TEXT
kander start recover <task-id> [--retry-attempt ID] [--via SHA] [--candidate SHA --verification TEXT]
kander start report <task-id>
kander resume [--agent <configured-agent>] [--decision <reference> [--base <full-SHA>]] [--timeout SECONDS] (--message TEXT | --message-file FILE) [--launcher <launcher>] <task-id>
kander resume --adopt --decision <reference> <task-id>
kander notify [--pane PANE] [--timeout SECONDS] (--message TEXT | --message-file FILE) <task-id>
kander dismiss [--timeout SECONDS] <task-id>
kander check [--all] [task-id ...]
kander check delivery --base <ref> [--commit <ref>]
kander check overlap --source <ref> [--head <ref>]
kander guard-write <path>
kander subscribe [--follow] [--refresh SECONDS] [--heartbeat SECONDS] --watch <task-id> [--watch <task-id>]...
kander review [agent] [--task <id>] [--run-id <id>] [--batch-id <id>] [--previous-run-id <id>] [--requirements-file <JSON>] [--requirement-decision <ROLE>=<decision-id>]... [--advance-file <JSON> | --advance-reason <text>] [--card-context] <CWD> <base-commit> <commit> <role> <task-goal|absolute-spec-path> [review-context] [reviewed-commit]
kander review open <absolute-CWD> <task-id> --role <ROLE>=<requirement>... [--base <full-SHA>] [--requirement-decision <ROLE>=<decision-id>]...
kander review plan <absolute-CWD> <absolute-plan.json>
kander review extend-plan <absolute-CWD> <absolute-extension.json>
kander review extend-plan --seal <absolute-CWD> <plan-id>
kander review assign <absolute-CWD> <absolute-assignment.json>
kander review disposition <absolute-CWD> <absolute-author-record.json> <expected-card-revision>
kander review dispose <absolute-CWD> <run-id> [--file <JSON>]
kander review interpret <absolute-CWD> <absolute-interpretation.json>
kander review map-legacy <absolute-CWD> <absolute-map.json>
kander review abandon <absolute-CWD> <absolute-abandon.json>
kander review aggregate <absolute-CWD> <batch-id>
kander review advance <absolute-CWD> <absolute-advance-request.json>
kander review close <absolute-CWD> <absolute-close-request.json>
kander review progress <absolute-CWD> <task-id>
kander review publication <absolute-CWD> <publication-id>
kander review finish <absolute-CWD> <batch-id> [--basis <ROLE>=<text>]...
kander review skip <absolute-CWD> <task-id> --reason <text> [--base <full-SHA>] [--requirement-decision <ROLE>=<decision-id>]...
kander review --schema
kander review <plan|extend-plan|assign|disposition|dispose|interpret|map-legacy|advance|close|abandon> --schema
kander deliver <task-id> --decision <reference> [--via-commit <commit>]
kander issue repo [--repo HOST/OWNER/REPO]
kander issue list [--repo HOST/OWNER/REPO] [--state open|closed|all] [--label NAME] [--search TEXT] [--limit N]
kander issue show NUMBER [--repo HOST/OWNER/REPO] [--comments]
kander issue import NUMBER [--repo HOST/OWNER/REPO] [--comments] [--type feature|bug|chore|research] [--large] [--difficulty <routine|standard|hard|frontier>] [--risk <low|medium|high|critical>] [--scale <S|M|L>] [--language LANG]
kander issue triage NUMBER [--card TASK_ID] [--repo HOST/OWNER/REPO] [--agent NAME] [--launcher NAME]
kander issue result NUMBER --card TASK_ID [--repo HOST/OWNER/REPO] [--agent NAME] [--launcher NAME] [--action start|inspect|apply|decide] [--file JSON]
kander issue result [--action apply|decide] --schema
kander web [--listen ADDR] [--allow-host NAME]... [--no-open]
```
