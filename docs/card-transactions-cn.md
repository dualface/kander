# 卡片事务、受控更新与崩溃恢复

本文档定义 Kander 的任务卡存储模型、SQLite WAL 事务协议、并发隔离以及崩溃恢复保证。

服务端将每个项目的看板与服务控制状态统一存放在 `<data>/projects/<dir>/project.sqlite`（`dir` 是 `projects.json` 中该项目的固定目录名，项目改名后不变）。客户端将修改提交给已绑定的服务端项目。仍使用旧版 v2-beta 文件 `board/` 布局的项目会在在线服务端启动时自动迁移至 `project.sqlite`（旧目录保留为 `board.v2-legacy` 备份）；离线 `kander server maintain --project NAME --maintenance` 保留为可选的手动方式。

任务的唯一身份标识为 `task_id`；`project.sqlite` 中的 `tasks` 行是状态的权威事实源。`internal/board` 始终在 SQLite 事务内解析任务状态，绝不在异步操作后使用过期缓存写入。

---

## 1. 核心原则与事务命令

所有任务卡变更必须通过受控 CLI 命令或 `(*board.Store).Write` / `board.Tx` Go API 执行：

```sh
# 查看详情与文档更新
kander show --json <task-id>
kander update <task-id> --document spec.md --file <UTF8-文件> --expect-revision <版本号>
kander update <task-id> --document plan.md --file <UTF8-文件> --expect-revision <版本号>

# 生命周期状态流转
kander move <task-id> working --owner <agent>
kander move <task-id> done --result completed
kander move <task-id> archived --result cancelled --reason <原因> --decision <决策引用>
kander move <task-id> trash --result trashed --reason <原因> --decision <决策引用>
```

### 核心约束

1. **卡片存储结构**：每张卡片在 `tasks` 表中占一行，并在 `task_documents` 表中保存 `spec.md` 与可选附件（`kander server export` 可将其导出为目录卡片）。
2. **乐观并发控制（CAS）**　`kander update` 必须提供 `--expect-revision`。`kander move` 可选用该参数，但不能与 `--owner` 同用。重放已保存的结果不会再次增加版本号。
3. **状态唯一事实源**：任务状态完全且仅由 `tasks.state` 列决定（`backlog`、`todo`、`working`、`handed_off`、`review`、`done`、`archived`、`trash`）。排序列 `tasks.state_rank` 由 `state` 在 `board.States` 中的下标派生；打开已有项目库时，Kander 会检查不一致的行并就地校正 `state_rank`，不改变修订号、正文或 schema 版本。
4. **合约冻结机制**：卡片首次进入 `todo` 时，任务规模（SIZE）、交接关系（`HANDOFF_TO`）及核心契约被严格冻结，如需修改必须通过 `--contract-decision-file` 记录显式决策。唯一例外：`working` 或 `review` 中的卡片可以把 `ACCEPTANCE_CRITERIA` 顶层条目行首的 `- [ ]` 与 `- [x]` 互相切换，不需要决策记录。`kander move` 的迁移表、这一冻结规则以及迁入 `archived` 或 `trash` 时的成员排除由生成的 `cardlifecycle` 决策核判定，执行账本的转换由 `executionledger` 决策核判定（[形式化验证](formal-verification.md#card-lifecycle-execution-ownership-and-server-claims-m1-m2)）。
5. **正文换行符**：`kander update --document spec.md` 会先将已存正文与提交内容中的 CRLF 统一为 LF，再比较受管字段、受管章节和冻结的契约。单纯的换行符差异不算修改。原文含有 CRLF 时统一以 CRLF 写入，否则使用 LF。其他文档和附件保留原始字节。
6. **archived 是最终态**：`archived` 没有任何出边。所有写操作都会拒绝已提交状态为 `archived` 的卡片（`board.archived_final`），因此 update、迁移、审核发布与 interpret、disposition 以及 WINDOW/SESSION 回写都会在修改任何行之前失败。迁入 `archived` 的那次 move 看到的仍是原状态。唯一的例外是 [审核证据](review-evidence.md#pruning-on-archive) 中的 archive 清理（`Tx.PruneArchived`）：它在 SQLite 写事务内删除 archived 卡片的审核副本，从不改写 `spec.md`、`plan.md`、`report.md` 或其他用户附件。

卡片显式填写的 `DIFFICULTY`、`RISK` 和 `SCALE` 都属于冻结契约。一旦存在就不能删除这三行。从 `todo` 起，即使提供契约变更决策，文档更新也不能降低已有的明确评估。当难度和规模足以确定 `SIZE` 时，Kander 会在更新时自动推导。任务列表仅显示显式填写的评估。旧卡仍可按 `SIZE` 路由。

文档 PUT 在同一 SQLite 写事务中按请求的幂等键在 `receipts` 表记录结果。重试成功的请求会返回原来的修订号。已记录的修订冲突即使在预期修订号与当前值相符后仍会重放。请重新读取卡片，修改后使用新键提交。

---

## 2. SQLite 存储布局与隔离性

每个项目使用单一 SQLite WAL 数据库（`project.sqlite`，通过 `modernc.org/sqlite` 打开，配置 `journal_mode=WAL`、`synchronous=FULL`、`foreign_keys=ON`、`busy_timeout=5000`），由单个服务端进程在数据目录锁保护下打开：

- **读事务（`Store.Read` / `ReadTx`）**：在一致的 WAL 快照上并发执行，不阻塞其他读或写操作。
- **写事务（`Store.Write` / `Tx`）**：通过 `BEGIN IMMEDIATE`（配合每个存储的 Go 写互斥锁）严格串行化，消除了多文件锁顺序与跨文件死锁面。

### `project.sqlite` 核心表

| 表 | 用途 |
|---|---|
| `tasks` | 权威任务行（`task_id`、`state`、`revision`、`contract_frozen` 及去范式化头部/评估/生命周期列）。 |
| `tasks_fts` | 与 `tasks` 同步的 FTS5 trigram 虚表，用于高效子串标题搜索。 |
| `task_documents` | `spec.md`、`plan.md`、`report.md`、审核副本与二进制附件（`BLOB`）。 |
| `group_documents` | 内部控制记录、审核证据与只读历史记录。 |
| `claims`、`group_claims`、`start_orders` | 任务认领租约、保留的历史任务组租约（只读，供 `kander server retirement` 检查）与已授权启动订单。 |
| `receipts`、`roster_parts`、`import_records` | 幂等回执、存活性名册分片与 v1 导入记录。 |
| `project_policy`、`project_policy_audit`、`binding_audit`、`rename_audit` | 项目策略、策略审计日志、仓库重绑与项目改名审计日志。 |
| `event_outbox`、`pending_control_events` | 回放至 `<data>/events.sqlite` 的事务事件发件箱与控制事件交接行。 |
| `project_meta` | Schema 版本、遗留项激活标记与项目元数据。 |

---

## 3. 原子事务与崩溃恢复

多表变更（更新 `spec.md`、修改 `tasks.state`、写入审核副件、更新认领、写入幂等回执、暂存 `event_outbox`）全部在单次 SQLite WAL 事务中原子提交：

```text
[1. BEGIN IMMEDIATE]
   获取单写者槽位；读取一致行并运行生成的决策核。

[2. 执行写入 - Apply]
   更新 tasks / task_documents / group_documents / claims / receipts / event_outbox。

[3. 提交 - COMMIT]
   SQLite 原子刷新 WAL 帧。若在 COMMIT 前崩溃，下次打开时 SQLite 自动整体回滚。
```

### 崩溃恢复与事件发件箱回放

- **无多文件半提交状态**：由于卡片状态、文档、认领、回执与 `event_outbox` 共享同一 SQLite 事务，进程崩溃不会留下未应用的 2PC 日志记录（旧版 `board/.kander/operations/pending/` 已退役）。
- **发件箱回放**：若在 `project.sqlite` 提交后、写入 `<data>/events.sqlite` 前崩溃，服务端启动时会在开放请求前将 `event_outbox` 排空并写入 `<data>/events.sqlite`，确保订阅方不漏事件。
- **离线维护**：在线服务端启动时会自动迁移旧版 v2-beta `board/` 项目；停服后运行 `kander server maintain --project NAME --maintenance` 保留为可选的手动离线迁移与完整性校验方式（对已迁移项目可直接运行 `kander server maintain --project NAME`）。重置全局事件库为独立命令，不得与 `--project` 混用：`kander server maintain --maintenance --reset-events`（同时传入 `--project` 与 `--reset-events` 会被 CLI 拒绝）。

---

## 4. WAL 检查点与清理

- **WAL 维护与 GC**：`kander server gc` 执行 `Tx.CompactReviewRuns`、过期幂等回执清理、陈旧名册清理以及 `project.sqlite` 的 `PRAGMA wal_checkpoint(TRUNCATE)`，以约束 WAL 体积。归档裁剪（`Tx.PruneArchived`）在归档移动自身的 SQLite 写事务内执行，并在项目启动/恢复时也会执行，不由 `kander server gc` 触发。
- **无独立旁路索引**：`tasks` 与 `tasks_fts` 位于 `project.sqlite` 内并与每次卡片写入在同一事务中更新，不存在异步索引重建延迟。

---

## 5. 审查产物

**审查二进制产物**：`Tx.PutDocument` / `Tx.PutGroupDocument` 直接以 `BLOB` 无损保存二进制附件，无需 base64 日志编码。

## 6. 旧卡上的首次账本写入

旧卡是指由旧版二进制启动的卡片：它包含 schema 1 的启动尝试记录，但没有持久化的转换记录。每次读取时都会动态合成其当前记录；首次写入会将该记录转为持久化记录。以下规则保证卡片此后继续正常工作：

- **写入入口**：首次写入可能来自 `RecordExecutionWindowEntry`、`RecordExecutionSessionEntry`、`BeginTakeoverEntry`、内部 `stageWindowRestore` 或重新认领（reclaim）（`RecordExecutionProcess` 仅作为测试兼容辅助函数存在）。
- **启动尝试原始记录不可变**：该次尝试的 `pending.json` 与 `result.json` 永不修改。
- **记录保留完成事实**：运行中尝试的合成记录会复制 `FinishedRevision`，因为读取器会拒绝修订号低于其完成修订号的运行中记录。
- **记录与卡片一致**：`OWNER`、`SESSION` 与 `WINDOW` 取自卡片本身。
- **旧接管获得独立记录**：`OWNER` 属于启动尝试原始记录所固定的身份之一，因此若卡片的 `OWNER` 与启动尝试不同，读取时会将其视为带有派生 ID 的记录。首次写入会保存该记录、该启动尝试的 `handed-off` 原始记录，以及一条从启动尝试指向该记录的 `handoff` 链接；调用方自身的链接紧随其后。仅变更 `SESSION` 或 `WINDOW` 无需新建记录。
- **合成前缀保持固定**：持久化链接按前缀之后顺序编号，因此前缀绝不依赖当前卡片状态，其长度由启动尝试决定。一旦存在持久化链接，认领（claim）或重新认领（reclaim）新增的链接会从首条持久化链接读取卡片事实；因此旧接管链接必须持久化而非动态合成。
- **旧重新认领带有标记链接**：1.0.0 中对未经释放的 `review/` 卡片执行 `kander move <id> working --owner <agent>` 时，只写入 `OWNER`、`STARTED_AT` 与一条认领记录行，没有 handoff，且保留原有 `SESSION` 与 `WINDOW`。此类卡片的前缀以一条指向卡片当前周期的合成 `reclaim` 链接结尾，并带有 `Unrecorded` 标记，当前记录为该周期的 `reclaim` 记录。卡片没有自己的新会话，可由 `kander resume --agent` 替换；`OWNER` 可以保持不变。
- **旧重新认领的判定条件**：启动尝试必须留下活跃记录或 handoff，前缀末尾的周期必须与当前不同，且卡片至少包含 2 条认领记录行。若周期变化但没有第二条认领行，则不纳入链中。存在持久化链接时，前缀末尾的周期取自首条持久化链接的 `FromCycle`，且首条链接指向派生记录，从而确保首次写入前后前缀一致。`Unrecorded` 标记永不持久化：它没有 JSON 表示形式，持久化链接也不能携带该标记。
- **不放宽任何校验**：读取器仍会将每条持久化记录与其原始记录逐项比对，因此丢失 `FinishedRevision` 或篡改 `OWNER` 的持久化记录仍会被判定为损坏。
