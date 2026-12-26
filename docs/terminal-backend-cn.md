# 终端后端与容器隔离

Kander 严格且仅通过 `internal/terminal` 包访问终端会话（如 `herdr`、`tmux` 或直接进程启动器）。

本文档阐明 `terminal.Backend` 接口定义、`WINDOW` 地址契约、后端能力标志位（Capabilities）以及杜绝调用者直接拼装命令行字符串的架构铁律。

---

## 1. 终端隔离的架构铁律

为确保跨异构终端复用器与操作系统的绝对稳定性，Kander 确立了严格的分层隔离边界：

```text
[ launch / liveness / notify / takeover / focus / tui ]
                         |
                         | (Backend 抽象接口与 Capabilities 标志)
                         v
                internal/terminal
                         |
       +-----------------+-----------------+
       |                                   |
[ 声明式后端 Declarative ]              [ 直接后端 Direct ]
 (herdr-core, herdr, luvus, tmux,       (foreground, console)
  tmux-session, dsh)
```

1. **禁止直接拼装终端命令**：调用者（`launch`、`liveness`、`notify`、`takeover`、`focus`、`tui` 等）**绝不**构建命令参数列表，**绝不**直接调用终端二进制可执行文件。统一通过 `terminal.Lookup`、`terminal.ParseWindow`、`terminal.ResolveAuto` 获取后端实例并调用其接口方法。
2. **基于能力位（Capabilities）降级**：调用层基于 `terminal.Capabilities` 判定功能支持，绝不按名称硬编码字符串比较（例如检测是否支持容器使用 `caps.Has(terminal.CapContainer)`，而非判断 `launcher == "herdr"`）。
3. **单向依赖层次**：`internal/terminal` 绝不反向导入任何上层编排包。

---

## 2. 包职责划分

| 包路径 | 核心职责 |
|---|---|
| `internal/terminal` | 定义 `Backend` 接口、`Address`、`Target`、`PaneFacts`、`Topology`、可选扩展（`ProcessInspector`、`AgentLister`、`ContainerPlacer`、`PaneDirectoryReader`、`BackgroundLaunchers`）及 `DeclarativeBackend` 引擎。 |
| `internal/terminal/builtin` | 注册内置声明式定义（`definitions/herdr-core.json`、`herdr.json`、`luvus.json`、`tmux.json`、`dsh.json`）与核心 Go 钩子。 |
| `internal/terminal/herdr` | 承载 herdr 套接字会话汇报、面板聚焦与来源就绪校验专用钩子（`CheckOriginReady`，在设置 `HERDR_SOCKET_PATH` 时校验该控制通道并执行 `herdr workspace get <HERDR_WORKSPACE_ID>`）。套接字钩子按 `HERDR_SOCKET_PATH` 拨同一个控制通道：POSIX 为 unix socket，Windows 为命名管道 `\\.\pipe\` 加该路径。 |
| `internal/terminal/herdrcore` | 承载 `herdr-core` 的 `background_ready` 钩子（不触发自启动的 POSIX Unix 套接字探测与 Windows `hc server status --json` 探测，与 `kander doctor` 共用）、`SnapshotCallerSpace`（在同机 `kander start authorize` 时快照 `herdr.space`）与 `place_container` 钩子（按调用方所在 space、源终端已关闭时的快照 `fallback_space` 或唯一项目匹配 space 创建新标签页 ID，并通过 `herdr-app` 布局文档为其命名并置尾）。 |
| `internal/terminal/direct` | 承载无容器后端（`foreground`、`console`）。所有容器分配方法均返回 `terminal.ErrUnsupported`。 |
| `internal/terminal/terminaltest`| 将测试二进制作为 Fake 终端的测试夹具。 |

---

## 3. `WINDOW` 地址契约

任务卡通过 `WINDOW` 字段记录其绑定的终端会话地址，固定格式为：

$$\text{WINDOW} = \langle\text{launcher}\rangle{:}\langle\text{opaque}\rangle$$

仅有负责该启动器的后端实现才有权解析与格式化 opaque 不透明部分：

| 启动器 | 不透明格式 | 解析后的 `Address` 结构体 |
|---|---|---|
| `herdr-core` | `<terminal>` | `Container` = `Pane` = hc 终端地址（如 `t8`） |
| `herdr` | `<tab-id>:<pane-id>` | `Container` = 标签页 (`w0:...`), `Pane` = 面板 |
| `dsh` | `<container>:<pane>` | `Container` = `c7-1234`, `Pane` = `p7-1234`（序号与 dsh 宿主 PID；由 `kander-dsh` 插件驱动，不参与 `auto`） |
| `luvus` | `<pane-id>:<pane-id>` | `Container` = `Pane` = luvus pane id (`7`) |
| `tmux` | `<session-id>:<window-id>:<pane-id>` | `Session` = `$0`, `Container` = `@1`, `Pane` = `%1` |
| `tmux-session` | `<session-name>:<window-id>:<pane-id>` | `Session` = `kb-<project_key>`（冲突时追加 `-2`..`-9`）, `Container` = `@1`, `Pane` = `%1` |
| 声明式用户定义 | 由定义 schema 中 `address` 字段以冒号拼接 | 映射为命名的定义地址字段 |
| `foreground` / `console` | *(无)* | 纯启动器名称；不可拆分 |

---

## 4. 能力标志位（Capabilities）

后端通过 `terminal.Capabilities` 显式声明其支持的功能：

| 能力标志 | 说明 | dsh | herdr | herdr-core | luvus | tmux / tmux-session | foreground / console |
|---|---|:---:|:---:|:---:|:---:|:---:|:---:|
| `Container` | 支持分配隔离的标签页或窗口 | 支持 | 支持 | 支持 | 支持 | 支持 | 不支持 |
| `Focus` | 支持将焦点切到指定窗口/面板 | 支持 *(记录供 Kander 视图使用)* | 支持 | 不支持 | 支持 | 支持 | 不支持 |
| `PaneMetadata` | 支持读取窗格自定义变量 | 支持 | 不支持 | 支持 *(标签)* | 不支持 | 支持 | 不支持 |
| `ForegroundProcess` | 支持检查当前前台运行的 PID 与进程名 | 支持 | 不支持 | 不支持 | 不支持 | 支持 | 不支持 |
| `AgentIdentity` | 支持 Agent 握手汇报身份校验 | 不支持 | 支持 | 支持 | 支持 | 不支持 | 不支持 |
| `ProgramStatus` | 身份与状态来自 OSC 7501 上报 | 不支持 | 不支持 | 支持 | 不支持 | 不支持 | 不支持 |
| `SessionReport` | 支持双向会话握手通道 | 不支持 | 支持 | 不支持 | 不支持 | 不支持 | 不支持 |
| `WaitOutput` | 支持原生屏幕输出模式等待 | 不支持 *(轮询)* | 支持 | 不支持 *(轮询)* | 不支持 *(轮询)* | 不支持 *(轮询模拟)* | 不支持 |
| `POSIXOnly` | 仅支持 POSIX 环境 | 支持 | 不支持 | 不支持 | 支持 | 支持 | 不支持 |
| `Detached` | 脱离托管的后台独立进程 | 不支持 | 不支持 | 不支持 | 不支持 | 不支持 | 仅 console |

`ProgramStatus` 细化了 `AgentIdentity`：窗格不直接上报 Agent 名称，而是上报程序经 OSC 7501 报告的 `status.app`（`PaneFacts.AgentApp`）。调用方统一经 `PaneFacts.MatchAgent` 比对预期 Agent，结果分为四种：匹配、另一 Agent、未决（预期会上报的 Agent 尚未上报，或其声明不可读），以及不上报（预期 Agent 声明从不上报且窗格未上报 app）。未决从不判定为已停止。对于不上报的 Agent，窗格不提供 Agent 名称，调用方改由会话标记（`MatchAgentSessionWith`）验证归属，且无运行状态可查。`terminal.AddressFreeBackend`（用于 `--pane` 覆盖或无 `WINDOW` 卡片的后端选择）会跳过 `ProgramStatus` 后端，因为这类终端仅靠 Kander 启动时写入的标记保留会话信息。

---

当无终端进程也能创建其容器时，启动器即可用于后台启动：其定义声明 `background: true`（见 [Terminal definitions](terminal-definitions.md)）、属于容器启动器，且满足平台、二进制和必需的非 `auto_only` 环境变量条件（`terminal.BackgroundLaunchers`，用于 `kander doctor` 的静态主机扫描）。实时就绪探测（`terminal.LiveBackgroundLaunchers` 与 `terminal.ResolveBackground`）还会要求声明的 `background_ready` 钩子返回 `HookOK`，且不会启动已停止的后端。内置后台启动器为 `herdr-core`（优先级 250，由 `herdr-core-background-ready` 实时探测）与 `tmux-session`（优先级 0）。Worker 心跳会动态上报 `terminal.LiveBackgroundLaunchers`，供其他主机向本机下发启动指令（见 [Hosts and start orders](distributed-server.md#hosts-and-start-orders)），从而保证服务端与 `ResolveBackground` 对当前可用后台后端的认知一致。对于 `launcher: auto` 的同机预约启动，`terminal.OriginEnvKeys` 声明式枚举启动器的白名单定位变量（排除 `PATH` 与凭据/密钥类变量），`terminal.SnapshotOriginSpace` 抓取可选的 space 快照，`DeclarativeBackend.OriginReady` 在认领前验证源终端存活，而 `terminal.ResolveSameFamilyBackground` 会优先解析同一定义内的实时后台启动器（例如 `tmux` -> `tmux-session`），再回退到 `terminal.ResolveBackground`。

---

## 5. 核心操作接口

每个后端操作均接收 `terminal.Conn`（包含可执行路径与调用方 runner）：
- `ProbeRunner`：带有超时或默认配额，管理并收割进程树。
- `SpawnRunner`：启动普通子进程，仅遵守 context 超时。

声明了 `unset_env` 的定义步骤不使用 `Conn.Run`，而是经由 `Conn.RunEnv`（为空时回退到 `ProbeEnvRunner`）执行，确保任何 runner 都不会将所列环境变量遗留在子进程环境中（见 [Terminal definitions](terminal-definitions.md#steps)）。

| 操作方法 | 说明 |
|---|---|
| `Prepare` | 解析目标程序、平台兼容性、PATH 及运行环境变量。 |
| `CreateContainer` | 分配新标签页/窗口并返回其 `Address`。 |
| `WaitReady` | 在给定的毫秒预算内等待容器终端就绪。 |
| `RunCommand` | 发送初始命令行给窗格执行。同时接收由调用方按 POSIX 窗格 shell 引好号的启动目录。tmux 在 `exec` 之前进入该目录，其他后端忽略它。 |
| `PaneDirectory` | 可选扩展 `PaneDirectoryReader`：窗格前台进程的工作目录。启动时用它确认窗格已进入启动目录。 |
| `SetSessionMarker` | 给窗格打上 Kander 静态会话标记。 |
| `ReportSession` | 汇报 Agent 启动身份至复用器套接字。 |
| `PaneFacts` | 检查窗格存活、前台进程、标记元数据及上报的会话身份（`AgentSession` 值与 `AgentSessionKind` 种类）。 |
| `ReadOutput` | 读取窗格当前屏幕缓冲区文本。 |
| `WaitOutput` | 等待窗格屏幕输出匹配指定模式。 |
| `DeliverText` | 向窗格输入文本并追加回车。 |
| `Focus` | 将指定标签页/窗格切换到用户前台展示。 |
| `CloseContainer` | 干净关闭容器标签页或窗口。 |

---

## 6. 会话身份解析

`ProcessInspector` 是独立于必需 `Backend` 接口的可选扩展。`ProcessFacts(ctx, conn, pane)` 返回恰好在该窗格观测到的前台进程 PID 与名称。旧的 Go 后端与定义保持有效；未声明 `process_facts` 的声明式后端返回 `ErrUnsupported`。内置 herdr 与 hc 操作在暴露进程事实前都会校验窗格归属。hc 仅暴露其观测到的前台进程组组长，而非完整进程树；缺少前台信息时不提供证据，也不用于在 `ProgramStatus` 后端上修复 Agent 会话。启动层将其与 Linux 进程实例及打开文件证据结合，仅用于修复缺失的 Codex 身份；仅靠终端进程事实不足以证明会话匹配。

`AgentLister` 是面向 `AgentIdentity` 后端的第二项可选扩展。`AgentList(ctx, conn)` 在默认探测预算内一次调用上报所有 Agent 窗格（`AgentPane`：窗格、Agent、状态、会话值与种类，以及可选的 `ProgramStatus` app 与会话标记）；未声明 `agent_list` 的声明式后端返回 `ErrUnsupported`。窗格未出现在列表中并不能证明其已退出，调用方需再通过 `PaneFacts` 确认。`liveness.ObserveAgentStatus` 借此驱动 TUI 的 Agent 状态展示。`AgentPane.Facts` 即使在 app 尚未上报前也会保留 `ProgramStatus` 标志，并与单窗格观测共享状态归一化逻辑。

`Target.Title` 是新容器的展示标题（如标签页名）。启动层对所有启动都将其留空：任务 Agent（启动、恢复接手）、对话、Issue 分诊与细化均留空，因此每个标签页都以容器标签命名（`kb-<卡片标题>`、`chat-<时间>`、`issue-<仓库>-<编号>`）。标题为空即表示采用容器标签。该字段保留给定义与放置器使用：定义可在 `create_container` 中以 `{title}` 读取，`place_container` 以 `title` 接收。

`ContainerPlacer` 是第三项可选扩展。`PlaceContainer(conn, address, target, label)` 在 `CreateContainer` 成功后立即运行并返回告警字符串（无异常或无需放置时为空）。将其与 `CreateContainer` 分离是因为后者不返回告警；放置动作绝不会导致启动失败。`launchAgent` 会将非空告警追加到启动结果告警中，或在调用方未收集告警时输出到 stderr。声明式后端通过 `place_container` 钩子实现该扩展，未声明则不执行任何操作；`direct` 等 Go 后端不实现它。`kander terminal test` 也会像正常启动一样对创建的容器调用该扩展，因此在 Herdr App 终端内测试 `herdr-core` 时同样会打开一个随测试终端一同关闭的标签页。

`SessionReport.Context` 将调用方取消信号传递至声明式钩子、套接字握手与回读。传入 nil context 时保持原有的仅超时启动汇报行为。启动时的会话汇报仍为尽力而为；通知阶段的修复则要求回读与重新校验成功后方可常规投递。

具备 `AgentIdentity` 的后端以“种类 + 值”上报窗格会话（`AgentSessionKind`、`AgentSession`）。缺失种类按兼容语义视为直接 ID。所有消费端共享唯一的三态判定 `terminal.MatchAgentSession(ctx, agent, kind, value, reference)`：

- **匹配**：上报身份解析为卡片记录的会话引用。`id`（或缺失 kind）按字符串原样比较，从不按 UUID 解析。
- **不同**：已解析身份指向另一会话。
- **不确定**：身份缺失、种类未知或无法解析——既不能证明匹配也不能证明失配，绝不作为 stopped 证据。

`kind: "path"` 经 agent 定义中的 `session.file` 声明解析：文件只经 `internal/fs` 安全边界打开（拒绝符号链接/reparse/特殊文件；POSIX 叶节点以非阻塞方式打开，FIFO 失败而非挂起），在声明的 `max_bytes` 内读取首行，JSON 头必须携带声明的 `id_field`，以及配置了时的 `type_field`/`type_value` 匹配值。格式不支持、文件缺失或不可读、头超长、头不合规、agent 未声明，一律返回带可诊断原因的不确定。文件内容从不执行、从不越首行扫描，读取在既有探测预算内并检查调用方上下文。

`ReverseLookup` 遍历终端上报的全部行（不限于记录的 tab/workspace）：通过 `expect`、`checks` 与声明式 `match`（agent 过滤）的行成为候选，按同一规则解析其会话身份。恰好一个解析匹配即结果；确定的零匹配返回 `terminal.MatchError{Matches:0}`；多个确定匹配返回带计数的 `MatchError`；任一不可判定的同 agent 候选返回 `terminal.IncompleteLookupError`——未完成的查找，调用方必须按未知处理，绝不能当作唯一匹配或已证缺席。

---

## 7. 错误分类体系

后端操作返回结构化的 `*terminal.CommandError` 错误：

1. **`KindExec`**：进程无法启动（找不到二进制或 context 超时）。
2. **`KindExit`**：命令退出码非 0，包含原始 `Code` 和 `Stderr`。
3. **响应解析错误**：`KindNotJSON`、`KindNotObject`、`KindMissingResult`、`KindInvalidResponse` 标识声明式步进输出不合规。
4. **容器已消失**：窗格退出属于客观事实（`PaneFacts.Gone = true`），绝不作为未捕获异常抛出。
5. **不支持的操作**：调用后端未声明能力的方法将明确返回 `terminal.ErrUnsupported`。
6. **查找结果**：`terminal.MatchError`（已完成查找、零或多个匹配）与 `terminal.IncompleteLookupError`（存在不可判定候选、查找未完成）区分缺席、歧义与不可判定。

---

## 8. 内置 luvus launcher

内嵌的 [`luvus.json`](../internal/terminal/builtin/definitions/luvus.json) 提供 `luvus` launcher,用于在 [luvus](https://github.com/RizRiyz/luvus) pane 中运行 Kander。仅支持 POSIX。

- **前置条件**:`luvus` 在 `PATH` 中,`LUVUS_ENV=1` 且 `LUVUS_PANE_ID` 非空(两者由 luvus 在其 pane 中设置)。`LUVUS_ENV=1` 时 `auto` 以优先级 150 选中 luvus,低于 `herdr-core` (250) 与 `herdr` (200),高于 `tmux` (100)。
- **最低版本**:`pane split` 支持 `--cwd` 的首个 luvus 正式版(上游 PR #480);luvus 0.14.3 及更早版本不支持。luvus server 也必须是该版本:升级后请重启 server。
- **容器**:`pane split <LUVUS_PANE_ID> --no-focus --cwd <cwd>`,然后 `pane move --new-tab`、用卡片标签 `pane name`、再 `pane focus` 回到调用方 pane。容器就是 pane 本身,所以 `WINDOW` 为 `luvus:<pane>:<pane>`。
- **目录校验**:旧版 CLI 会静默忽略 `--cwd`,旧版 server 会忽略新 CLI 传来的目录;两种情况下 split 都成功,但新 pane 开在锚 pane 的目录。因此 `create_container` 用 `agent get` 读回新 pane(在目录上报前短暂轮询),只有上报目录等于请求目录或其解析符号链接后的形式时才接受。否则关闭新 pane 并以升级提示失败,`start` 把卡片回滚到 `todo/`,不启动 agent。
- **session 身份**:luvus 通过自己的集成 hook 上报 agent 的 session。每个 agent 执行一次 `luvus integration install <agent>`,`pane_facts` 和反查才能拿到 session id。Kander 不绑定自己的 session hook。
- **已知限制**:新 pane 移到新 tab 时调用方 pane 会短暂失去焦点。没有 luvus 集成 hook 的 agent(如 cursor、pi)不上报 session:liveness 仍能确认记录的 pane 中的 agent 与状态,但 `notify` 无法直接投递,pane 地址变化后的反查保持未完成(`unknown`),不会判为 `stopped`。普通 shell pane 的 agent 字段是 shell 名。tmux 与 luvus 嵌套时,`auto` 按上述优先级选择。
- 全局 share 目录（`~/.local/share/kander/terminals/luvus.json`）中名为 `luvus.json` 的用户定义会整体替换这个内嵌定义；要使用内置定义，请删除旧的手写副本。

---

## 9. 内置 `herdr-core` 与 `dsh` 启动器

- **`herdr-core`**（[`herdr-core.json`](../internal/terminal/builtin/definitions/herdr-core.json)）：驱动 Herdr App 背后的 `hc` 终端内核，支持 POSIX 与原生 Windows x64。`HC_TERMINAL_ID` 非空时 `auto` 优先级为 250（高于 `herdr` 200、`luvus` 150、`tmux` 100）。声明 `background: true` 与 `herdr-core-background-ready` 钩子（POSIX 直接连接解析出的 Unix 套接字，Windows 调用 `hc server status --json`，绝不自动拉起已停止的内核）：内核存活时 Worker 心跳自动上报 `herdr-core`，`ResolveBackground` 优先选用 `herdr-core`（250）而非 `tmux-session`（0）；内核未运行时返回 `HookDegraded` 并跳过。通过 OSC 7501（Program Status Protocol）识别支持上报的 Agent 状态；对不上报 OSC 7501 的 Agent 同样可直接运行，凭 `kander.session` 标签识别并显示为 `unreported`。新终端通过 `internal/terminal/herdrcore` 的 `place_container` 钩子放入带标题的独立标签页并置于 space 末尾：有 `HC_TERMINAL_ID` 时读取调用方 `herdr.space`（遇到 `not_found` 时依次回退至 `SnapshotCallerSpace` 抓取的 `fallback_space`，或在 `origin_fallback` 为 `"true"` 时回退至唯一项目匹配 space）；无 `HC_TERMINAL_ID` 时优先使用 `fallback_space`，否则按 `terminal.list` 在项目目录内的本地存活终端及 `herdr-app` 布局中的 `folder` 解析唯一匹配 space。`deliver_text` 步骤声明 `unset_env: ["HC_TERMINAL_ID"]`，避免 `hc` 给 `/exit` 等命令加上 `<hc from="…">` 标签；批量观察通过 `hc connect --json` 读取完整列表，并通过可选 `ProcessInspector` 暴露 `get.foreground`。完整细节见英文权威文档 [Terminal backends](terminal-backend.md#9-the-built-in-herdr-core-launcher)。
- **`dsh`**（[`dsh.json`](../internal/terminal/builtin/definitions/dsh.json)）：通过 `kander-dsh` 插件套接字驱动，显式 `--launcher dsh` 使用，不参与 `auto` 自动选择；详见 [dsh launcher](dsh-launcher.md)。
