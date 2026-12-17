# 代码审查处置与完成门禁

> Historical translation: the report-format section below describes the former strict protocol. For current schema 2 behavior, `review interpret`, and pending-interpretation gates, use the [English specification](review-disposition.md#receiver-interpretation). Existing schema 0/1 evidence is unchanged.

本文档描述 Kander 的审查生命周期、结构化审查结论（Findings）管理、作者处置（Author Disposition）跟踪以及完成门禁（Completion Gate）验证机制。

`internal/board` 负责定义数据模型、持久化解析、受控发布与纯结构校验；`internal/review` 提供 CLI 命令、Reviewer 提示词组装与 Git 验证。`board` 绝不反向依赖 `review`。

---

## 1. 概览与工作流流水线

任何处于活跃状态的任务卡在移入 `done` 之前，必须具备明确的审查计划。即便审查被跳过或不适用，也必须封存明确的评估记录。

```text
+-------------+      +---------------+      +-------------------+
|  审查计划   | ---> | 运行审查代理  | ---> |   提取结构化结论  |
| Review Plan |      | Reviewer Run  |      | Extract Findings  |
+-------------+      +---------------+      +-------------------+
                                                      |
                                                      v
+-------------+      +---------------+      +-------------------+
|  批次关闭   | <--- | 推进目标提交  | <--- |   作者修复/处置   |
| Batch Close |      | Advance Target|      | Author Disposition|
+-------------+      +---------------+      +-------------------+
      |
      v
+-------------+
| 移入 "done" |
+-------------+
```

1. **审查计划（Review Plan）**：指定审查角色（`PMQA`、`Security`）与批次代码基线。
2. **审查运行（Reviewer Run）**：独立的审查 Agent 运行并输出结构化审查结论块。
3. **分配（Assignment）**：将审查结论明确指派给具体的任务卡。
4. **作者处置（Author Disposition）**：任务所有者（OWNER）修复或解释结论，记录 Commit SHA 与验证证据。
5. **目标推进（Target Advance）**：批次目标 Commit 随着修复补丁前移。
6. **批次关闭（Batch Close）**：所有审查要求均通过或完成机械验证后，关闭批次，解锁 `move done`。

---

## 2. 执行周期与计划

卡片移入 `done` 必须持有已封存（sealed）的审查计划。空的审查索引绝不等于审查通过。

本节以及第 5、6 节中的判定（周期重绑、被删除的 required batch、恢复记录、成员义务、计划扩展、batch 目标推进、视图聚合、关闭与解决）由生成的决策核 `internal/statemachine/reviewobligation` 与 `internal/statemachine/reviewplan` 做出。它们的 Lean 定义与证明位于 `formal/`，见 [形式化验证](formal-verification.md)。看板把持久化记录投影为决策核状态，并持久化决策核接受的结果；此处描述的行为不变。

### 计划管理命令

```sh
kander review plan <绝对工作目录> <绝对路径-plan.json>
kander review extend-plan <绝对工作目录> <绝对路径-extension.json>
kander review progress <绝对工作目录> <task-id>
```

CWD 参数应为工作树的绝对路径。客户端解析符号链接并规范化路径后在本地检查 Git。`review plan` 的 JSON 字段 `cwd` 也必须是指向同一目录的绝对路径。`board.SameReviewCWD` 在 Windows 上忽略大小写和斜杠方向，在 POSIX 上区分大小写。服务端在计划、运行和关闭证据中记录 `project:<id>`，不同客户端可以使用不同的本地路径。

### 单批次计划示例

```json
{
  "schema": 1,
  "sealed": true,
  "plan_id": "implementation-cycle",
  "author": "coordinator",
  "basis": "已确认的任务与本项目 AGENTS.md 规范",
  "cwd": "/absolute/group-worktree",
  "report_language": "zh-CN",
  "task_ids": ["20260907-example-task"],
  "batches": [{
    "batch_id": "batch-one",
    "task_ids": ["20260907-example-task"],
    "base": "<完整-base-sha>",
    "target_commit": "<完整-target-sha>",
    "requirements": {
      "PMQA": "required",
      "Security": "N/A: 本仓库 AGENTS.md 规定 Security 角色免除"
    }
  }]
}
```

- **审查角色**：标准计划使用两角色：`PMQA` 与 `Security`。历史的四角色与六角色计划仍可读且可正常关闭。
- **N/A 处理**：如果某角色免除，必须显式记录规则依据（`N/A: <原因与规则依据>`）。
- **非 Git 项目**：当所有角色均为 `N/A` 时，`base` 与 `target_commit` 可填写 `"N/A"`。只要有任何角色为 `required`，必须提供完整的 40 位 SHA。

### 周期重新绑定（Rebinding）

当 `kander move <id> working --owner <agent> --decision <reference>` 修改了 `STARTED_AT` 时，原计划状态会变为 `requirements-needed`。从 `review/` 回收卡时必须带 `--decision`。
- `kander review progress` 会输出所有变更成员的 `rebind_cycles`。
- 调用 `extend-plan` 携带 `rebind_cycles` 原子重新绑定周期。历史运行、失败记录与作者处置均完整保留。

```json
{
  "plan_id": "implementation-cycle",
  "expected_revision": 1,
  "author": "coordinator",
  "basis": "用户指定了新 OWNER；整个任务组的审查义务全部保留",
  "rebind_cycles": {"20260907-example-task": "<progress 返回的当前 cycle 摘要>"}
}
```

成员的全部批次都关闭之后再重绑，新执行周期就没有批次复审。计划在 `cycle_batch_from` 中记录能够复审新周期的第一个批次的位置：该成员第一个未关闭的批次，或者计划末尾。该位置之后没有批次时，`kander move <id> done` 会拒绝，所以移除那个未关闭的批次之后仍然欠一个批次：`kander review progress` 在 `pending` 中列出 `cycle-batch:<task-id>`，并给出带 `task_id` 的动作 `append-cycle-batch`。用 `extend-plan` 的 `batch` 追加一个批次。已封存的计划只在批次包含这样的成员时才接受，并且该批次仍受普通链规则约束：`previous_batch_id` 是最后一个批次，`base` 等于它关闭时的目标。这个批次可以实际复审，也可以走显式 N/A 路径，把每个角色写成 `N/A: <原因与规则依据>`。成员的批次还开着时重绑，只要该批次留在计划中，就不需要新批次，因为它在新周期内关闭。

`done/` 成员不受影响：其他成员的后续批次、不含该成员的未关闭批次、其他成员的重绑，都不改变它的 `check`、coordinator 镜像，以及已完成的 wrap-up。已完成的 wrap-up 仍然绑定当时的计划终点。

### run 的周期绑定

`run.json` 与 sidecar 记录 `member_cycles`：run 创建时每个成员的执行周期。新的关闭要求结论 run 是每个留下成员当前周期的 run。其他周期的 run 不能关闭未关闭的批次，它留在批次中，所以计划仍然不能隐藏它。计划收编的批次、重绑时未关闭的批次都如此。`kander review close` 拒绝，并写明 run、角色、成员与批次。`kander review progress` 在 `pending` 中列出 `stale-run:<批次>/<角色>/<成员>`，动作为 `rerun-current-cycle`，`kander move <id> done` 用同一项拒绝。

有两条出路。在新 commit 上用 `--advance-file` 与 `--previous-run-id` 运行该角色：链可以从旧周期开始，链头复审当前周期。或者在同一 commit 上运行该角色，用 `superseded_runs` 取代旧 run。两条路上，旧 run 的 finding 都继续约束。

已关闭批次继续有效，其中的 run 不需要当前绑定。没有绑定的 run 来自旧版本。它只在周期未变化时才算开放批次或收编批次的证据，也就是成员的执行链排除 `emptyCycle` 之后只有一个周期。这是破坏性变化：旧周期 run 不再满足闸门，升级时曾在复审中途 reclaim 的卡要多做一次复审。

### 被删除的 required 批次

删除含 `required` 角色的批次不会结束这次复审。计划在 `drop_obligations` 中记录批次、角色、当时在 `working/` 或 `review/` 的成员，以及从哪个位置起的批次才算数。后续删除保留之前的记录。删除 N/A 批次不留记录。

- 后续批次包含该成员、要求该角色并关闭后，该成员的记录结束。N/A 不算，不含该成员的批次对它不算。已排除成员不再欠复审。
- 某角色没有要求它并包含该成员的后续批次时，`seal` 拒绝。这样的批次可以与 seal 在同一请求中到达。done 仍然等它关闭。
- `kander review progress` 在 `pending` 中列出 `dropped-review:<成员>/<角色>`，动作为 `append-required-batch`。`kander move <id> done` 用同一项拒绝。
- `drop_batches` 接受可选的 `decision`（用户决定引用），此时不留记录。只含空白时按没有决定处理。
- 之后也可以用 `release_obligation`（`{"kind": "dropped", "task_ids": [...]}`）加 `decision` 结束记录。已封存的计划接受它，并保持封存。没有记录的成员被拒绝。
- 两种 `decision` 都留在 `plan-history`。与 `--decision` 一样，Kander 不能验证它来自用户。它们都不结束恢复义务，也不结束新执行周期欠的批次。
- 计划还在 `dropped_roles` 中按成员记录每个被删除批次要求它的角色。带 `decision`、解除义务或后续批次关闭之后，这条记录都保留，因为重置会让复审证据失效。成员重置时，这些角色进入它的恢复义务，所以删除与重置的先后不影响结果。

### 没有计划时的恢复

`kander coordinator recover` 处理没有计划的成员时，写入 `plan_id` 为空的 `recovery-reviews/<task-id>.json`。记录的角色来自之后创建的计划，后续删除从计划中拿走的角色也留在记录里，带 `decision` 时同样如此。

- 至少有一个角色时，每个角色都需要包含该成员、要求该角色的已关闭批次，结论 run 必须是当前周期 run。N/A 不算，`release_obligation` 被拒绝。
- 没有角色时计划全部是 N/A，`kander move <id> done` 拒绝，直到 `release_obligation`（`{"kind": "recovery", "task_ids": [...]}`）加 `decision` 记录用户决定。这个决定留在记录与 `plan-history` 中。改为追加 required 批次也能解除，已封存的计划接受这个批次。

有计划的成员重置时规则不变：记录写明计划的角色与该成员的 `dropped_roles`，只有其位置之后关闭的批次才能解除。`release_obligation` 不适用。

欠恢复义务时，`kander review progress` 列出 `recovery-review:<成员>`，并为每个仍缺的角色列出一条 `recovery-role:<成员>/<角色>`。`kander move <id> done` 用同样的条目拒绝。

恢复义务只绑定它自己的成员。在 `done/` 的成员，或者从 `done/` 进入 `archived/` 的成员，已经带着解除的义务过了闸门，也不能再进新批次。所以 `kander review progress` 不再为它列出恢复义务或 `append-cycle-batch`，其他成员的后续批次给计划增加角色时，也不因此阻塞那个成员。


### 成员排除（Member Exclusion）

`kander move` 把 plan 成员或任务组成员移入 `archived/` 或 `trash/` 时，在同一事务中写 `exclusions/<task-id>.json`：排除 ID、计划、任务组、来源与目标状态、结果、执行周期、原因、决定引用。只有这个 move 写这份记录，两个状态都没有回路，所以排除无法伪造来逃避复审。从 `done/` 移入 `archived/` 不写记录。从 `done/` 移入 `trash/` 要写，因为这张卡不再算已交付。

- 计划、批次、关闭、分配、解读、历史映射的写入跳过已排除成员与全部已归档成员的副本，校验也不再比对这些副本。已有的副本保持原样。
- 封存跳过已排除成员：它不需要被任何批次点名（批次再也不能点名它），其余成员仍可封存计划。这既适用于用 `add_members` 加入的成员，也适用于建计划时就在计划里的成员，无论它离开前是否有批次点名过它。
- 闸门豁免只给已排除成员。它的执行周期不需要重绑，完成校验只覆盖其余成员。`done/` 之后归档的成员保留自身事实，不享受豁免，只是不再欠恢复义务（见「没有计划时的恢复」）。
- 新 run 只列仍在批次中的成员。排除之前准备的 run 不向已排除成员写副本（`skipped_members`），并为其余成员结算；同 ID 重试保留该 run 自己的成员。没有成员的批次不关闭：批次链跨过它，wrap-up 证据止于最后一个还有成员的批次。它只通过欠缺的 `withdrawn` 记录阻塞其他成员。
- 已排除成员的已分配 finding 在写 `withdrawn` 记录之前，继续阻塞聚合、推进与关闭（见「状态流转规则」）。没有记录，或者最新状态是 `confirmed` 或 `unverifiable` 的 finding 算作欠缺；最新状态是 `fixed`、`rejected`、`deferred`、`waived` 或 `withdrawn` 的不算。在没有成员的批次中，这样的 finding 阻塞其他成员的 `kander move <id> done`，直到写入记录。写入记录不需要先关闭该批次。卡已在 `done/` 时，其他成员之后才退出不影响这张卡。新的分配拒绝已排除成员，所以这种批次中从未分配的 finding 不需要记录，也不阻塞。
- `kander coordinator reconcile` 只接受 move 写下的终态。以 `RESULT: completed` 归档的成员需要 `FINISHED_AT`，这是 `done/` 的事实。有已存执行链的成员需要排除记录，并且记录的状态、结果、执行周期与卡一致。没有已存执行链的成员只校验结果字段。

### 递增多批次计划（Multi-Batch Planning）

对于分阶段交付的任务组：
1. 初始化时设置 `"sealed": false`，仅包含第一批次。
2. `batch-one` 关闭后，调用 `extend-plan` 追加 `batch-two`。
3. 在最后一批次指定 `"seal": true` 封存计划。

```json
{
  "plan_id": "implementation-cycle",
  "expected_revision": 1,
  "author": "coordinator",
  "basis": "前一批次已关闭；接收下一批次交付",
  "seal": true,
  "batch": {
    "batch_id": "batch-two",
    "previous_batch_id": "batch-one",
    "task_ids": ["20260907-example-task"],
    "base": "<上一批次已关闭的 target-sha>",
    "target_commit": "<下一批次的 target-sha>",
    "requirements": {
      "PMQA": "required",
      "Security": "N/A: 项目规则"
    }
  }
}
```

---

### 无交付批次

没有交付提交的卡（验证卡、调研卡）没有需要保护的已评审补丁。同时满足以下三条的批次是**无交付批次**：`base` 和 `target_commit` 是同一个完整 SHA，没有角色是 `required`，并且它不是非 Git 的 `N/A` 批次。建计划时两个值都取命令 CWD 所在仓库的 `HEAD`，所有角色都写 `N/A: <原因和规则依据>`。

有交付的批次保持严格的关闭检查：命令 CWD 所在仓库的 `HEAD` 等于目标，工作区干净。无交付批次改用以下检查：

- 目标是命令 CWD 所在仓库里 `HEAD` 或它的祖先（`git merge-base --is-ancestor <target> HEAD`）。这项检查在关闭的其他 Git 检查前后各做一次。目标不在历史里时失败，错误给出目标和观察到的 `HEAD`，不写任何记录。
- 工作区可以有未提交改动，`HEAD` 也可以已经前进，例如其他卡集成进了该 CWD 所在的分支。
- 新批次是无交付批次时，`review plan` 和带 `batch` 的 `review extend-plan` 做同样的祖先检查，所以取自其他分支的目标在建计划时就失败。

关闭记录写明观察到的事实。`git.head` 仍等于批次目标，`git.observed_head` 是关闭时命令 CWD 所在仓库的 `HEAD`，`git.no_delivery` 为 `true`。这两个新字段在其他关闭记录里都省略，所以此前写入的关闭记录重新编码后字节不变。board、`kander check` 和 `move done` 只接受无交付批次上带标记、且 `observed_head` 是完整 SHA 的记录；有交付批次的关闭记录带这两个字段会让门禁失败。不带标记的关闭记录对任何批次仍然有效。本改动之前的 Kander 版本读不了带新字段的关闭记录。

服务模式下，这些 Git 检查由客户端在它拿到的 CWD 所在仓库里运行：服务端从不运行 Git，并把计划存在 `project:<id>` 这个标识下。客户端把关闭请求和证据（包括 `no_delivery` 与 `observed_head`）一起发出。服务端不信任这个标记：board 会在批次不是无交付批次时拒绝它，所以绕过客户端构造的请求也会被拒绝，并且不写任何记录。线路协议版本不变。旧版本的服务端会把这两个证据字段以及下面的 `retarget_batches` 当作未知字段拒绝。

### 改正未运行批次的目标

写错的 `base` 或 `target_commit` 以前无法修复：`drop_batches` 必须保留一个批次，`sync_targets` 只能把批次目标抄进计划，计划也不能建两次。`retarget_batches` 同时改正一个没有 run、没有 advance、没有关闭记录的已规划批次的这两个值。封存的计划也接受，计划保持封存；批次已经 aggregate 也接受。

```json
{
  "plan_id": "implementation-cycle",
  "expected_revision": 2,
  "author": "coordinator",
  "basis": "目标写成了被测提交的前一个提交",
  "retarget_batches": {
    "batch-one": {
      "previous_base": "<当前 base sha>",
      "previous_target": "<当前 target sha>",
      "base": "<新 base sha>",
      "target": "<新 target sha>"
    }
  }
}
```

- `previous_base` 和 `previous_target` 是比较并交换的值，必须等于批次记录和计划里的当前值。新值必须与当前值不同。四个值都是完整 SHA；非 Git 的 `N/A` 批次不能改正。
- 在命令 CWD 所在仓库里，`base` 是 `target` 的祖先。新批次若是无交付批次，目标还必须是 `HEAD` 或它的祖先。
- 批次链保持连续：后一批次的 `base` 等于前一批次的 `target`，有已规划后继的批次保持原 `target`。先用 `drop_batches` 移除后继，或者只改 `base`。
- 一个事务更新计划、计划在各卡上的副本和批次记录。计划 revision 和批次 revision 各加一，`plan-history/<plan>/<revision>.json` 保存旧计划和带作者与依据的请求。
- 批次已 aggregate 但未关闭时，同一事务重写聚合视图及其卡上副本。批次 revision 变了，旧的 `view_hash` 不能再关闭它：重新运行 `review aggregate`，再用新的哈希 `review close`。所以最小 N/A 序列在 close 时才发现目标写错，也能恢复。
- 此操作与其他 `extend-plan` 操作互斥。批次已有 run、advance 或关闭记录时失败，不写任何记录。

### 把已启动的成员加入未封存的计划

组计划可以在准备好审核的成员启动后就创建，不必等组里最后一个成员。`add_members` 在计划未封存时，加入后来启动的组成员。它只改变计划成员（计划的 `task_ids`），不改变哪些卡属于这个组；有协调检查点的组仍然不接受新的组成员。依赖组外工作的卡不能这样加入：它进入后续的组，或者用 `coordinator remove-member` 移出，锚点规则保持不变。

```json
{
  "plan_id": "implementation-cycle",
  "expected_revision": 2,
  "author": "coordinator",
  "basis": "第三个成员已启动",
  "add_members": ["20261118-third-member-task"]
}
```

- 每个新成员都必须处于 `working/` 或 `review/`，`TASK_GROUP` 与计划成员相同且非空（成员没有共同组的计划，例如一张独立卡的计划，不接受新成员），不属于任何计划，没有成员排除记录，没有计划外批次的运行，并且报告语言与计划的 `report_language` 相同。
- 看板在同一事务内检查全组。若另一个未封存的计划仍有未排除的非终态成员，加入会被拒绝。候选成员的运行必须属于本计划的批次。为已有成员处理过的计划外批次不覆盖候选成员。其他尚未加入任何计划、未排除的非终态组员不能有任何运行记录。检查也包括已放弃的运行。
- 上述计划冲突也会阻止新建计划。创建即封存、单独 `seal` 和追加 `batch` 时封存都会检查组内是否还有未排除、未进入终态且无计划指针的卡。已启动的卡用 `add_members` 加入。尚未启动且不应阻塞封存的卡，在用户决定后用 `kander coordinator remove-member` 移出。
- 计划不能已封存，`expected_revision` 必须等于计划修订号。列表不能为空，且必须是有效的任务 ID。该操作与其他所有 `extend-plan` 操作互斥，包括 `resolve_batch`。
- 一个请求就是一个决定：有一张卡不满足条件，就什么都不写，错误写出该卡和不满足的条件。
- 一个事务记录 `task_ids` 中的卡、每个新成员当前的执行周期（写在计划里，也写在 `tracked-cycles/<id>.json`）和计划指针 `task-plans/<id>.json`，并重写每个仍接收副本的成员的计划副本（已排除或已归档的成员保留旧副本）。计划修订号加 1，`plan-history/<plan>/<revision>.json` 保存加入前的计划和这次请求。
- 新成员不在任何已有批次里，所以没有为它欠下的批次。像其他成员一样，在前一批次关闭后用 `batch` 追加包含它的批次；在每个未被排除的成员（包括新成员）都进入某个批次之前，`seal` 会被拒绝。
- 服务模式下请求在服务端执行。每个已启动新成员的持有者，和每个已启动计划成员的持有者一样，用 `kander review confirm` 确认同一份发布材料。先升级服务端再升级客户端：旧服务端会拒绝未知字段 `add_members`。

---

### 计划外批次的处理

成员在计划外批次中有 run 时，`kander check`、`kander review progress`、`kander move <id> done` 都报 `unplanned execution batch: <batch-id>`。当前版本在批次产生前就拒绝这样的 run，但旧版本留下的 run 仍在看板上。这种批次不能加入批次链，因为后继批次的 base 必须等于前驱批次关闭时的目标。改用 `extend-plan` 的 `resolve_batch` 接受它。

```json
{
  "plan_id": "implementation-cycle",
  "expected_revision": 3,
  "author": "coordinator",
  "basis": "batch-three reviewed the range of the old batch",
  "resolve_batch": {
    "batch_id": "old-batch",
    "covering_batch_id": "batch-three",
    "findings": [{
      "run_id": "old-run",
      "finding_id": "PMQA-001",
      "status": "fixed",
      "basis": "the next commit updates the document",
      "fix_commit": "<full SHA>",
      "verification": "batch-three reviewed the fix"
    }]
  }
}
```

这个请求是单独的操作，与 `extend-plan` 的其他操作互斥。CWD 必须是计划的工作树。已封存的计划也接受它，并保持封存。计划的 `batches` 不变，计划外 run、批次记录、`reviews/<run_id>/`、`REVIEWS` 索引行都不变。

全部满足以下条件时才接受：

- 批次有 run，不在计划中，并且计划至少含它的一个成员。
- 每个 run 都已定稿并发布完成，没有 run 等待 `review interpret`。没有报告的失败 run 没有 finding 需要列出。留有可读报告的失败 run 与其他 run 相同。留有不可读报告的失败 run 被拒绝，因为它不能解释，它的 finding 未知。
- `covering_batch_id` 指定本计划的一个已关闭批次。它的 base 等于计划外批次的 base 或是其祖先，它的目标等于计划外批次的目标或是其后代。
- 计划外批次每个 `required` 角色在覆盖批次中也是 `required`。计划外批次中属于该计划且未被排除的成员都是覆盖批次的成员。
- `findings` 把每个 run 的每个 finding 各列一次，不含其他项。must-fix finding 是 `fixed`，或者带 `decision`（用户决定引用）的 `rejected`。其他 finding 是 `fixed`、`deferred` 或 `rejected`。每项都有 `basis`，`fixed` 还需要 `fix_commit` 与 `verification`。
- `fix_commit` 是所属 run 的 commit 的严格后代，并且是该角色在覆盖批次的结论 run 的 commit 或其祖先。
- 本计划没有处理过这个批次。

限制：只接受一个覆盖批次。范围跨 2 个已关闭批次时没有覆盖批次，请求被拒绝。

`internal/review` 执行 Git 检查，把边交给 `internal/board`；后者与自己推导的边比较，不调用 Git。计划在 `resolved_batches` 中保存记录，含批次修订号、全部 run ID 与报告哈希、已验证的边，`plan-history` 保存相同的记录。`kander review plan` 忽略这个字段。`kander review progress` 打印记录，每个 finding 的处理结果都能读到。

门禁按当前记录重新验证这些条件。批次新增 run、批次修订号变化或报告变化，都让 `kander check` 与 `kander move <id> done` 再次失败。另一个计划外批次单独失败。

`done/` 的成员与其他计划写入一样接收新的计划副本，已归档成员不接收。被排除的成员不需要在覆盖批次中。执行周期变化不阻止处理，也不能阻止：批次处理之后 `review progress` 才能给出 `rebind_cycles`，所以重绑在处理之后。批次中不属于本计划的成员由它自己的计划处理。带处理记录的看板需要认识 `resolved_batches` 的版本；v1.0.0 把它当作未知字段并拒绝计划。归档清理与其他证据一起删除计划和 `plan-history`。

还没有计划的卡仍能在所有计划之外的批次中运行审核，这个 run 会阻止它进入计划：建一个含该卡的新计划报 `unplanned execution batch: <batch-id>`，`extend-plan` 的 `add_members` 以含 `<task-id> has a run in batch <batch-id>, which no batch of plan <plan-id> names` 的错误拒绝它。批次处理和放弃都解除不了这个拒绝：新计划和新加入的成员不看 `resolved_batches`，准入也计入已放弃的 run。出路是建一个新计划，让它的第一个批次点名这个批次，并与批次记录完全一致：成员相同（只有该卡），`base`、`target_commit`、`requirements` 与报告语言相同；绑定有任何不同都报 `existing batch/plan mismatch`。这样新计划接收该批次，run 是否已放弃都一样，所以被 `add_members` 拒绝的卡可以用这种方式进入自己的计划。

## 3. 结构化结论与历史报告映射

每个审查 Agent 的报告末尾必须输出且仅输出一个独立的围栏代码块：

````text
```kander-findings
{
  "FINDINGS": [{
    "id": "PM-01",
    "tier": "medium",
    "text": "结论的完整原始文本",
    "evidence": "file.go:42; 具体触发条件与影响"
  }],
  "NON_BLOCKING": []
}
```
````

### 校验规则

- **数组完备性**：`FINDINGS` 和 `NON_BLOCKING` 两个数组必须同时存在。
- **严重度分级**：
  - `FINDINGS`（阻塞性缺陷）：仅接受 `blocking`、`high`、`medium`。
  - `NON_BLOCKING`（非阻塞建议）：仅接受 `low`、`recommend`、`suggest`。
- **ID 唯一性**：ID 在两个数组间全局唯一。
- **血统追踪（Lineage）**：增量复审中继承自上一轮的缺陷必须明确指向其直接前驱：
  ```json
  "lineage": {"run_id": "上一轮的 run_id", "finding_id": "PM-01"}
  ```
- **机械性缺陷**：支持可选分类标签：`mechanical: "documentation" | "dead-code" | "redundant-test"`。

### 历史非结构化报告映射

对于历史无格式报告（`findings_schema = 0`），使用如下命令手动映射，不重写原始文件：

```sh
kander review map-legacy <绝对工作目录> <映射文件.json>
```

映射文件中引用的代码行与原文引用必须与原报告逐字一致。

---

## 4. 指派与作者处置记录

```sh
kander review assign <绝对工作目录> <指派文件.json>
kander review disposition <绝对工作目录> <处置记录.json> <期望卡片版本号>
kander review aggregate <绝对工作目录> <batch-id>
```

### 结论指派

审查产出的缺陷必须显式指派到具体卡片：

```json
{
  "run_id": "pm-first",
  "batch_id": "batch-one",
  "author": "coordinator",
  "basis": "按各任务修改范围指派",
  "items": {
    "PM-01": ["20260907-example-task"]
  }
}
```

### 作者处置记录

任务卡当前的 `OWNER` 对指派给自己的缺陷提交处置记录：

```json
{
  "record_id": "pm01-author-first",
  "run_id": "pm-first",
  "finding_id": "PM-01",
  "batch_id": "batch-one",
  "task_id": "20260907-example-task",
  "author": "codex",
  "report_hash": "<report.md 的 SHA-256>",
  "original": "与结论项完全一致的原始文本",
  "status": "fixed",
  "basis": "针对目标源码与真实调用链路已验证",
  "fix_commit": "<完整修复-sha>",
  "verification": "go test ./internal/auth -v"
}
```

### 状态流转规则

| 处置状态 | 允许范围 | 是否阻塞批次关闭？ | 说明 |
|---|---|---|---|
| `confirmed` | 阻塞性缺陷 | **是** | 已确认，等待修复。 |
| `unverifiable` | 阻塞性缺陷 | **是** | 无法复现。 |
| `fixed` | 阻塞 / 非阻塞 | 否 | 必须提供 `fix_commit`（严格晚于 target）和 `verification` 测试验证记录。 |
| `rejected` | 阻塞 / 非阻塞 | 进入未决列表 | 必须陈述客观事实依据。 |
| `waived` | 仅限 Security | 否 | 任务执行 agent 用 `accepted-risk` 记录保留风险的决定和依据。 |
| `deferred` | 仅限非阻塞项 | 否 | 延期处理，需记录原因。 |
| `withdrawn` | 仅限已排除成员 | 否 | 由编排者写入，需要 `withdrawal.exclusion_id` 与 `withdrawal.decision`。不计为修复。 |

`withdrawn` 记录通过 `kander review disposition` 提交，修订号用已排除卡的修订号。编排者从 `kander review progress <task-id>` 取得 `exclusion_id`，其 `pending` 还列出仍欠的 `withdrawal:<run>/<finding>/<task>`。原件保存在账本中，因为已归档的卡不接受写入。聚合视图在 `runs[].withdrawn` 中单独列出这些记录，与作者处置分开。

---

## 5. 目标推进、增量复审与批次关闭

### 1. 推进批次目标（Advance）

提交修复补丁后，推进批次的目标 Commit：

```sh
kander review advance <绝对工作目录> <推进请求.json>
```

请求包含 `{batch_id, expected_revision, advance: {previous_target, target, reason, deliveries, foreign_commits}}`。要求 Git 工作区干净。

有已计划的后继批次时，两个入口都拒绝，因为后继批次的 base 不可变，必须等于本批次关闭时的目标。错误列出后继批次。用 `extend-plan` 的 `drop_batches` 移除它们：只接受没有 run、推进、关闭的末尾批次，已封存的计划会重新打开，批次记录保留，所以同一 ID 不能换 base 回来。关闭之后用新 ID 追加下一批次，再次封存。

该命令以及带 `--advance-file` 的增量复审，在任何已分配 finding 没有作者处置时都会拒绝。机械性条目也算。错误列出每个 `task/run/finding`，批次与计划都不变。没有记录的已分配 finding 表示修复轮次尚未结束，目标推进会越过它。

修复派发通常绑定 base 上的 run。旧版二进制在修复轮次结束之前推进过的批次仍可恢复：派发的 base 等于当前目标，引用的 run 可以位于该批次推进链的早期目标上。推进链只取自 `batch.advances`，不访问 Git。

### 2. 增量复审（Incremental Review）

启动增量审查并关联前置轮次：

```sh
kander review [agent] --task <task-id> --batch-id <batch-id> --previous-run-id <run-id> <CWD> <base-commit> <commit> <role> <task-context>
```

注：`kander review --schema` 以及 `kander review <plan|extend-plan|assign|disposition|interpret|map-legacy|advance|close|abandon> --schema` 均支持无项目绑定直接查看字段结构（`--json` 输出结构化对象），各 JSON 输入文件参数亦支持传入 `-` 从 `stdin` 有界读取（单次调用至多一个 `-`）。

系统会自动将上一轮报告、不可篡改的作者处置记录以及汇总视图载入审查 Agent 上下文。

### 3. 机械性修复关闭门禁（Mechanical Fix Closure）

每份机械修复评估用 `finding.run_id`、`record_id` 和 `task_id` 唯一标识一条处置记录。角色结论运行中，每项必修问题的最新处置若为机械修复，必须恰有一份评估。重复、缺失和多余的评估都会阻止关闭。作者必须是关闭批次的人，问题 ID、报告哈希、修复提交和类别必须与引用的证据一致。

如果**所有**待决修复均为机械性（如文档拼写修正、无用代码清理），门禁允许将 `passed_at` 前移，无需重新调用审查 Agent。

关闭请求中必须附带 `mechanical` 校验数组：

- `paths`：这条 finding 的修复改动的文件，使用已排序、去重的仓库相对路径。每个申报文件必须在结论 run 的 commit 到本条评估的 `fix_commit` 之间发生变更。不得使用绝对路径或 `..`。
- `diff_hash`：下列命令 stdout 的小写 SHA-256。每个路径都加 `:(literal)`。
- `facts`：说明无逻辑变更的事实验证证据。`documentation` 评估申报代码文件时，结案者必须确认新增行只修改注释；工具无法跨语言检查这一点。

```sh
git diff --no-ext-diff --no-textconv --no-renames --binary --full-index --no-color <run-commit> <fix-commit> -- ':(literal)<path>'
```

有 mechanical 评估的角色，其**修复范围**是结论 run 的 `commit..passed_at`。结案入口先检查原有的逐条文件和哈希绑定，再执行以下检查：

- 该角色所有成功 run 中，每条最新的 `fixed` 处置记录，其 `fix_commit` 必须等于 `passed_at` 或是它的祖先。非阻断项和早期 run 也算。拒绝信息列出 run、finding 和修复提交。下一步是修正 `passed_at` 或运行增量复审。
- 每个修复范围的全部变更文件，必须被关闭请求中**所有** mechanical 评估的 `paths` 并集覆盖，包括其他角色的评估。取范围 diff 时不加路径过滤。拒绝信息列出该范围的每个未申报文件。下一步是补全评估申报，或运行增量复审。
- `dead-code` 或 `redundant-test` 评估申报的文件，在所属角色的整个修复范围内必须没有新增行；同一文件也被请求中任一 `documentation` 评估申报时豁免。判定使用 `git diff --no-ext-diff --no-textconv --no-renames --ignore-space-change --numstat -z`，忽略空白数量变化，并将二进制改动视为含新增行。拒绝信息列出含新增行的文件，并要求增量复审。`documentation` 只豁免自身申报的路径。

以上拒绝都不会写入关闭记录。被拒后，运行该角色的增量复审：`kander review --task <task-id> --batch-id <batch-id> --previous-run-id <结论-run-id> <CWD> <base> <target> <role> <task-context>`（必要时先推进批次目标）。改用新 run 结案，之前的 mechanical 修复就不再需要同 run 评估。新检查只约束结案入口；历史 `VerifyClosedReviewGit` 保留原有的按申报路径校验 diff 和哈希的逻辑，`ReviewMechanicalGit` 和 `closed.json` 的保存格式不变。

### 4. 关闭批次（Close Batch）

汇总所有轮次与作者处置记录并关闭：

```sh
kander review aggregate <工作目录> <batch-id> > /tmp/batch-view.json
kander review close <工作目录> <关闭请求.json>
```

```json
{
  "batch_id": "batch-one",
  "expected_revision": 2,
  "view_hash": "<aggregate 输出的 SHA-256>",
  "author": "coordinator",
  "roles": {
    "PMQA": {
      "run_id": "pmqa-fixed",
      "passed_at": "<完整-sha>",
      "basis": "逐项核对合约与质量结论"
    }
  },
  "resolved_failures": {},
  "opinions": []
}
```

有交付的批次只在目标恰为 `HEAD` 且工作区干净时关闭。无交付批次在 `HEAD` 仍包含目标时即可关闭，工作区可以有未提交改动，详见[无交付批次](#无交付批次)。

---

## 5.5 并行副本与取代根运行

必需角色的每个成功运行都必须在结论链上（结论运行及其 `previous_run_id` 祖先）。唯一的例外是可选 `superseded_runs` 列出的运行：并行副本，或已取代的根运行。

```json
"superseded_runs": {
  "pmqa-twin": {"replacement": "pmqa-fixed", "basis": "与 pmqa-first 在同一提交上并行启动"},
  "pmqa-old-root": {"replacement": "pmqa-fixed", "basis": "原 reviewer 不再可用", "decision": "<用户决定引用>"}
}
```

- 不带 `decision` 时只接受并行副本：链上有同提交、同 reviewer、同前驱的运行；或者该运行的前驱已被取代，并且它与结论运行同提交、同 reviewer。
- 带 `decision` 时，条目还可以取代无法入链的根运行，以及前驱带这种条目的运行。每个这样的运行都要有自己的条目。从结论链分叉的运行不符合条件。Kander 只记录决定引用，不验证。
- 每个条目增加 Git 声明：被取代运行的提交是替代运行提交的祖先。
- 条目保留在关闭记录中。被取代运行的原件、finding 与失败记录都保留，并继续约束关闭。

---

## 6. 完成门禁验证要求

执行 `kander move <task-id> done` 时会严格验证：
1. **计划封存**：审查计划为 `"sealed": true`。
2. **批次全关**：所有批次均已关闭且结论有效。没有成员的批次除外，这种批次只欠 `withdrawn` 记录。新关闭要求关闭时当前周期的结论，已关闭批次在周期变化之后继续有效。全部旧批次已关闭后才重绑的成员，必须有一个后续批次。删除义务与恢复义务都已解除。
3. **无未决阻碍**：所有阻塞性缺陷均处于 `fixed` 或合规 `waived` 状态。
4. **Git 祖先链**：所有通过 Commit 和修复 Commit 均为最终交付目标的直接祖先。
5. **产物完整性**：本地审查账本哈希与副本完全吻合，无断链或缺失。已排除成员与已归档成员的副本不比对。
