# 任务持久化派发协议

派发提案、正式准备的派发和执行者的接受回执各自有独立记录。用请求 ID 跟踪提案，用任务 ID 和派发 ID 跟踪业务轮次。

---

## 1. 派发生命周期与状态机

在 v2 中，通过 `notify` 发出的派发或非持有者执行的 `dispatch prepare` 会创建绑定当前代次和卡片修订号的协作请求。用 `kander request show <task-id> <request-id>` 查看提案。worker 预留请求、终端回显或确认读取请求文件都不会授予修改卡片的权限。

```text
notify --kind fix|sync|wrap-up   /   dispatch prepare (非持有者)
    -> request (open)
    -> dispatch prepare (持有者)
    -> request (accepted) + dispatch (prepared)
    -> move <task-id> working --dispatch-id <id> --execution-epoch <epoch>
    -> dispatch (accepted)
    -> move <task-id> review|done --delivery-commit <sha> ...
    -> dispatch (completed)
```

持有者可以直接准备派发。若已有提案，持有者须提交与提案完全一致的内容，服务端会核对代次、卡片修订号和接受时限。准备成功后，系统将意图写入 `dispatches/<id>/intent.json` 并分配执行 epoch。记录投递尝试后，派发可能处于 `delivery-unknown`。重试前用 `kander dispatch show <task-id> <id>` 核对。请求已为 `accepted` 时，派发仍可处于 `prepared`。携带派发 ID 和执行 epoch 移入 `working` 才会记录业务接受回执。`move done` 释放领取权时，服务端会在同一事务中将该代次的对应提案也结为 `done`。

---

## 执行周期、轮次链与结清

新的派发记录（schema 2）带两个由生产者计算的字段。`cycle` 是准备时卡的执行周期。`previous_dispatch_id` 是本卡上一个派发的 ID，第一个派发为空。派发的 release 带相同的 `cycle`。

接受、完成、结束、结清派发，以及轮换 epoch，都要求 `cycle` 等于当前执行周期。不相等时命令失败，错误写明执行周期已变化。schema 1 记录没有 `cycle`，仍然可用，所以升级时在途的派发不会卡住。它在链上的位置由回执的卡修订号决定。epoch 不能给轮次排序，因为 release 会重置 epoch。回执不能确定顺序时，coordinator 报错，不猜测。

`kander dispatch settle <task-id> <dispatch-id> <revision>` 结束当前执行周期中已完成轮次的绑定。它写不可变的 `dispatches/<id>/settlement.json`，并清除 `DISPATCH_ID` 与 `EXECUTION_EPOCH`。派发保持 completed，交付 commit 不变。对 reclaim 而言，结清等同 release。`kander move` 进入 `archived/` 或 `trash/` 时，在同一事务中结清已完成的绑定。

对已接受的轮次执行 `dispatch fail|cancel` 时必须带 `--decision`，因为 executor 可能仍在运行。

## 2. 派发分类与证据绑定

每次派发必须声明其类别（`kind`）并附带语义证据：

```sh
# 发起修复派发（--evidence-file 与 --message-file 均支持传 - 从 stdin 读取，单次至多一个 -）
kander notify <task-id> --kind fix --base <40位-SHA> \
  --evidence-file <证据文件.json> --message-file <UTF8-消息文件>

# 恢复未确认接收的派发
kander resume <task-id> --dispatch-id <id> --message-file <UTF8-消息文件>

# 检查派发状态或查看 JSON 输入字段结构（无项目绑定也可执行）
kander dispatch show <task-id> <id>
kander notify --schema
kander resume --schema
kander dispatch prepare --schema
kander dispatch authorize-wrap-up --schema
```

（`kander dispatch prepare`、`kander dispatch authorize-wrap-up`、`kander update --file` / `--contract-decision-file`、`kander notify` 与 `kander resume` 均支持传入 `-` 从 `stdin` 有界读取，单次调用至多一个 `-`。）

| 派发类别 | 目标流转 | 必须绑定的语义证据 |
|---|---|---|
| `fix` | `working` $\to$ `review` | 绑定对应批次 ID、缺陷 ID 以及此前已存在的作者处置记录。 |
| `sync` | `working` $\to$ `review` | 用于分支变基与环境同步。不接受审查缺陷绑定。 |
| `wrap-up` | `working` $\to$ `done` | 绑定已封存的审查终态 Commit、Git 集成 Commit 与主线分支引用。 |

不持有任务的客户端在发送 `dispatch prepare` 提案前先将它保存在本地。命令中断时，在原客户端用原意图文件重试。即使服务端已接受提案、客户端输出失败，未指定派发 ID 的命令也能通过本地回执找回生成的 ID。要另开一轮，请提供新的派发 ID。服务端明确拒绝且未创建提案后，原客户端可以沿用派发 ID 修正证据，修正后的请求会使用单独的操作键。

结果尚未确定时，请保持原文件不变。指定了派发 ID 的待确认提案会拒绝同一 ID 下的不同输入。恢复回执时，客户端会核对发送方、任务、代次、修订号、类别、消息、接受时限和派发内容。如果同一请求的事实有冲突，回执会保留待确认状态。找回的提案仍须由持有者接受。

---

## 3. `fix` 审查缺陷证据绑定

修复派发强制约束执行者必须严格针对指定的结构化缺陷进行修复：

```json
{
  "fix": {
    "batch_id": "batch-one",
    "findings": [
      {
        "run_id": "pm-round-two",
        "finding_id": "PM-02",
        "previous_run_id": "pm-round-one"
      }
    ],
    "authors": [
      {
        "finding": {"run_id": "pm-round-one", "finding_id": "PM-01"},
        "record_id": "author-one",
        "author": "codex",
        "artifact": {
          "task_id": "20260908-example-task",
          "path": "reviews/pm-round-one/dispositions/author-one.json"
        }
      }
    ]
  }
}
```

- **血统完整性**：系统自动校验 `findings` 必须来自指定批次且已显式分配给本卡片。
- **幂等性保障**：使用相同 `dispatch_id` 重试将继承原有绑定；在同一 ID 下篡改绑定将直接触发冲突拒绝。
- **创建时校验**：不持有任务的客户端用 `kander notify --kind fix`（或 `kander dispatch prepare`）发出提案。服务端创建新的 fix 提案时，在写入任何内容之前对证据校验一次。证据不通过的提案不会产生请求，命令一次列出证据的全部问题并失败，每条一行，发送方一轮即可改正。顺序固定：先批次，再按给定顺序的每条 finding，再按给定顺序的作者引用，最后是缺失的作者原件，按 finding 的 run、finding、record 排序。属于某条 finding 的行以 `<run_id>/<finding_id>` 开头，写明字段名、提供值和应为值。每条缺失的作者原件占一行，写出 `finding.run_id`、`finding.finding_id`、`record_id`、`author` 和 `artifact.path`，其中包括 lineage 上前几轮的原件。有 finding 失败时不比较作者原件，并用一行说明。这些行只含标识符、提交、任务 ID、作者名和卡内相对路径，不含 finding 的正文、证据或依据。拒绝的码是 `board.dispatch_evidence_invalid`（`board_rejected`，HTTP 422）。最后一行是下一步：经 `kander notify` 发出的，改正证据文件后重新运行，省略 `--dispatch-id` 或换一个新的 dispatch ID（被拒的 ID 留有完成的拒绝回执，同 ID 下换证据会得到 `idempotency_mismatch`）；经非持有者的 `kander dispatch prepare` 发出的，改正意图文件，更新或删去其中的 `created_at` 和 `confirm_by` 后重新运行，可以沿用同一个 dispatch ID，因为这次拒绝没有创建任何东西。已有提案的 dispatch ID 返回原提案，不再校验。
- **预备时校验**：持有者的 `dispatch prepare` 用同一份问题列表再校验一次，不带下一步。提案创建之后发生的变化，例如出现后继 run、批次推进、working 卡追加处置，在这里被拒绝。创建时的校验不保证之后的校验通过。

---

## 4. `wrap-up` 集成绑定与代行收尾（Wrap-up on Behalf）

### 标准收尾派发

以下是为存储兼容保留的旧版本地看板形式；所有 v2 客户端（包括使用默认 loopback 服务端的客户端）都使用下文的分布式形式。将已审查通过的最终 Commit 与已集成进主线分支的 Commit 建立绑定。主线分支由 `cwd` 所在检出（含其项目配置）的 `git.branch_mode` 决定：`main-develop`（默认）为 `develop`，`main-only` 为 `main`。`target_ref` 必须是 `refs/heads/<主线分支>` 或 `refs/remotes/origin/<主线分支>`；示例为 `main-develop`。卡片声明 `INTEGRATION_TARGET` 时，旧版校验器只解析证据指定的确切 `refs/heads/<目标>` 或 `refs/remotes/origin/<目标>`。`main-develop` 模式拒绝显式指定 `main`。

```json
{
  "wrap_up": {
    "git": {
      "cwd": "/absolute/worktree",
      "source_commit": "<40位审查终态-SHA>",
      "target_commit": "<40位集成到develop的-SHA>",
      "target_ref": "refs/remotes/origin/develop",
      "author": "coordinator",
      "basis": "用户确认推送及本地同步完成"
    }
  }
}
```

系统校验：
1. `source_commit` 严格等于封存审查计划的最终目标 Commit。
2. `source_commit` 确实是 `target_commit` 的直接祖先。
3. `target_commit` 包含在指定的 `target_ref` 分支中。

### 分布式收尾

所有 v2 客户端都处于分布式模式（省略 `server.url` 时使用默认 loopback 服务端），证据指向已发布的最终集成。从 `kander coordinator integration-show <target-ref>` 复制：`id` → `integration_id`，`request.execution_id` → `integration_execution`，`generation` → `integration_generation`，`request.commit` → `source_commit`，`observed_target` → `target_commit`，`request.target_ref` → `target_ref`。客户端把 `cwd` 写为 `project:<id>`。卡片声明 `INTEGRATION_TARGET` 时，回执必须指向 `refs/heads/<目标>`。

```json
{
  "wrap_up": {
    "git": {
      "integration_id": "i-<64-hex>",
      "integration_execution": "<request.execution_id>",
      "integration_generation": 3,
      "source_commit": "<request.commit>",
      "target_commit": "<observed_target>",
      "target_ref": "refs/heads/develop",
      "author": "coordinator",
      "basis": "已发布的最终集成回执"
    }
  }
}
```

缺少标识字段时，在创建任何请求或派发之前失败，并指出字段名；值不一致时指出回执中的值。完成校验在客户端进行：使用记录的工作树，清理后使用当前所在的同项目 checkout。`refs/heads/kander/<project>/...` 证据引用不随任务分支删除；卡片或其任务组完成后，由 Kander 的完成清理删除。详见 [Distributed Git integration](distributed-integration.md)。

### 代行收尾例外（Executor Exit Exception）

当原执行 Agent 进程意外退出无法收尾时，协调者可申请专用纪元代行收尾：

```sh
kander dispatch authorize-wrap-up <申请文件.json>
```

- **进程验证**：必须通过进程探针证实原 Agent 确实已完全停止。
- **权限严格收敛**：专用纪元**仅限**清理工作区并追加 `## WRAP_UP_RECORDS` 记录，严禁修改业务代码或伪造作者处置。

---

## 5. 执行者侧原子收据机制

执行 Agent 必须通过原子收据命令确认接收与完成：

```sh
# 1. 确认接收派发
kander move <task-id> working --dispatch-id <id> --execution-epoch <epoch>

# 2. 更新任务 spec（同时验证执行授权）
kander update <task-id> --document spec.md --file <文件> \
  --expect-revision <版本号> --dispatch-id <id> --execution-epoch <epoch>

# 3. 提交修复完成
kander move <task-id> review --dispatch-id <id> --execution-epoch <epoch> \
  --delivery-commit <修复-sha> --disposition <附件相对路径>

# 4. 提交收尾完成：使用收尾证据的 source_commit
#    （`kander dispatch show` 输出中的 intent.evidence.wrap_up.git.source_commit），不带 --disposition
kander move <task-id> done --result completed --dispatch-id <id> \
  --execution-epoch <epoch> --delivery-commit <收尾证据的-source_commit>
```

- **重放安全（Replay Safety）**：重复执行接收命令将返回 `replayed: true` 与原始收据，不会重复触发作业，版本号不发生自增。
- **授权拦截**：过期的纪元或不匹配的派发 ID 无法提交卡片状态流转。
