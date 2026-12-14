# 卡片事务、受控更新与崩溃恢复

本文档定义 Kander 的任务卡存储模型、文件级事务协议、锁排序层级以及崩溃恢复保证。

看板位于服务端的 `<data>/projects/<ProjectDirName(project.name)>/board/`。客户端将修改提交给已绑定的服务端项目。下文的路径以该项目目录或其看板目录为基准。

任务的唯一身份标识为 `task_id`；文件路径仅为运行时寻址结果。`internal/board` 始终在持锁状态下重定位路径，绝不在异步操作后使用过期的缓存路径进行写入。

---

## 1. 核心原则与事务命令

所有任务卡变更必须通过受控 CLI 命令或 `board.WithTransaction` Go API 执行：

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

1. **目录卡片结构**：所有卡片均以目录形式存在，内含 `spec.md` 及可选附件。
2. **乐观并发控制（CAS）**　`kander update` 必须提供 `--expect-revision`。`kander move` 可选用该参数，但不能与 `--owner` 同用。重放已保存的结果不会再次增加版本号。
3. **状态唯一事实源**：任务状态完全且仅由其所在的物理目录决定（`backlog/`、`todo/`、`working/`、`review/`、`done/`、`archived/`、`trash/`）。
4. **合约冻结机制**：卡片首次进入 `todo` 时，任务规模（SIZE）、任务组归属及核心契约被严格冻结，如需修改必须通过 `--contract-decision-file` 记录显式决策。唯一例外：`working` 或 `review` 中的卡片可以把 `ACCEPTANCE_CRITERIA` 顶层条目行首的 `- [ ]` 与 `- [x]` 互相切换，不需要决策记录。`kander move` 的迁移表、这一冻结规则以及迁入 `archived` 或 `trash` 时的成员排除由生成的 `cardlifecycle` 决策核判定，执行账本的转换由 `executionledger` 决策核判定（[形式化验证](formal-verification.md#card-lifecycle-execution-ownership-and-server-claims-m1-m2)）。
5. **正文换行符**：`kander update --document spec.md` 会先将已存正文与提交内容中的 CRLF 统一为 LF，再比较受管字段、受管章节和冻结的契约。单纯的换行符差异不算修改。原文含有 CRLF 时统一以 CRLF 写入，否则使用 LF。其他文档和附件保留原始字节。
6. **archived 是最终态**：`archived` 没有任何出边。`Transaction.Put`、`PutBytes` 和 `Relocate` 会拒绝已提交状态为 `archived` 的卡片（`board.archived_final`），因此 update、迁移、审核发布与 interpret、disposition、派发记录以及 WINDOW/SESSION 回写都会在暂存任何内容之前失败。迁入 `archived/` 的那次 move 看到的仍是原状态。服务端在启动时或运行中恢复未完成的记录。旧版卡片迁移由离线维护处理。无法重放的记录保留给服务操作员检查。唯一的例外是 [审核证据](review-evidence.md#pruning-on-archive) 中的 archive 清理：它在排他看板锁下、在卡片事务之外删除 archived 卡片下的审核副本，从不改写卡片文档。

卡片显式填写的 `DIFFICULTY`、`RISK` 和 `SCALE` 都属于冻结契约。一旦存在就不能删除这三行。从 `todo` 起，即使提供契约变更决策，文档更新也不能降低已有的明确评估。当难度和规模足以确定 `SIZE` 时，Kander 会在更新时自动推导。任务列表仅显示显式填写的评估。旧卡仍可按 `SIZE` 路由。

文档 PUT 按请求的幂等键记录结果。重试成功的请求会返回原来的修订号。已记录的修订冲突即使在预期修订号与当前值相符后仍会重放。请重新读取卡片，修改后使用新键提交。

---

## 2. 锁层级结构与隔离性

为杜绝并发多任务操作下的死锁，锁必须按严格、确定的顺序依次获取：

```text
1. board.lock          (全局板锁：读写共享，新建/移动/恢复时独占)
       |
       v
2. group locks         (组锁：按 group ID 字典序依次获取)
       |
       v
3. task locks          (任务锁：按 task ID 字典序依次获取)
       |
       v
4. journal.lock        (日志锁：极短时间独占，保护 pending->committed 重命名与清理)
```

### 控制文件布局（`board/.kander/`）

| 路径 | 用途 |
|---|---|
| `locks/board.lock` | 全局看板互斥锁（POSIX `flock` / Windows `LockFileEx`）。 |
| `locks/<task-id>.lock` | 每个任务独立的句柄；读共享，写独占。 |
| `locks/journal.lock` | 保护预写日志原子发布与日志目录分区。 |
| `versions/<task-id>.json` | 记录 `{revision, operation_id, contract_frozen}`。 |
| `operations/pending/` | 存放未提交的持久化事务预写记录。 |
| `operations/committed/` | 存放已成功提交的历史事务记录。 |

---

## 3. 两阶段提交（2PC）与崩溃恢复

多文件变更（如更新任务正文、跨目录移动、写入审查附件）均通过两阶段预写日志（WAL）原子提交：

```text
[1. 准备阶段 - Prepare]
   将操作记录写入 -> operations/pending/<operation-id>.json (phase: "prepared")
   文件持久化同步 (通过 internal/fs 原子替换)

[2. 执行阶段 - Apply]
   创建附件目录 -> 写入文件 -> 重命名卡片目录 -> 更新版本号

[3. 提交阶段 - Commit]
   在 journal.lock 独占保护下：
   将记录 marker 原子更新为 phase: "committed"
   原子重命名：pending/<id>.json -> committed/<id>.json
```

### 发布中断及恢复

- 阶段为 `"prepared"` 的待处理记录会阻止其范围内的读写，并返回 `board.transaction_pending`。受影响的服务请求收到 HTTP 503 `not_ready`。读取方不修复日志。
- 服务端在启动时重放未完成的事务，然后才就绪。运行中的服务端由索引重建工作者持项目锁和独占的 `board.lock` 重放。每次尝试只要完成了至少一条 prepared 记录，就清空启动缓存、重置事件流并通知主机。没有 prepared 记录后，工作者为本次恢复结算一次认领并延长活跃租约，然后对齐索引。
- 阶段为 `"committed"` 的待处理记录已经应用。恢复时只补齐到 `committed/` 的重命名，不重复写入旧内容。运行中补齐重命名也会清空启动缓存、重置事件流并通知主机。只有重命名不会触发认领结算。
- 离线运行 `kander server maintain --project NAME` 也会重放日志。普通写入和移动不需要运行该命令。离线选项 `--maintenance` 用于旧版卡片迁移，包括恢复有活跃卡片时被中断的迁移。
- 如果 `server.log` 报告某个事务无法重放（`board.transaction_conflict`），由服务操作员检查保留的证据。服务端不会自行完成该事务。

---

## 4. 日志保留与分区管理

- **已提交日志保留**：每次提交与恢复后，系统在 `journal.lock` 下执行最佳努力清理。常量 `committedJournalRetention = 100` 保留最近的 100 条已提交记录，避免过度占用存储与扫描开销。
- **迁移证据保护**：任何关联活跃迁移暂存区（`.kander/migrations/<operation-id>`）的记录，不受 100 条上限限制，始终保留用于验证。
- **分区布局**：新版 Kander 严格将记录分为 `pending/` 和 `committed/` 两个子目录。检测到旧版扁平 `operations/<id>.json` 时会提示运行 `kander server maintain --project NAME --maintenance` 进行归类。

---

## 5. 审查与持久化派发扩展

1. **审查二进制产物**：`Transaction.PutBytes` API 支持无损存储二进制附件。日志中通过 `"binary": true` 与 base64 记录非 UTF-8 数据。
2. **持久化派发授权**：来自持久化派发（Dispatch）的更新操作必须同时附带 `--dispatch-id` 和 `--execution-epoch`，写入时同时校验卡片版本与执行授权。
