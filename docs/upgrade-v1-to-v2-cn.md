# 从 Kander 1.x 升级到 2.0 指南

[English](upgrade-v1-to-v2.md) | 简体中文 | [日本語](upgrade-v1-to-v2-ja.md)

本指南帮助 Kander 1.x 用户平滑升级到 Kander 2.0，完整覆盖：二进制升级、首次启动自动升级向导（配置迁移、旧项目 `kanban/` 导入与绑定）、随时重跑命令 `kander migrate`、v2 核心使用变化以及常见问题排查。

## 升级前准备

1. **停止活跃的 v1 执行 Agent**：在导入旧项目前，请先停止该仓库正在运行的 v1 Agent，避免导入过程中继续写入本地 `kanban/`。
2. **单机全局唯一 `kander`**：安装 v2 会替换全局路径上的 1.x 可执行文件。Kander 只在发现新版本时提醒（在 v2 终端看板状态栏出现提醒后按 `u` 查看并复制指令），从不自行替换程序。
   - **Homebrew**：若 1.x 通过 Homebrew 安装，请运行 `brew update && brew trust dualface/tap && brew upgrade dualface/tap/kander && hash -r`（若要安装预发布版 `kander-beta`，请先卸载旧公式再安装 `dualface/tap/kander-beta`，避免 `PATH` 同时存在两个 `kander`）。
   - **直接下载压缩包**：macOS 与 Linux 强烈建议改用 Homebrew（`brew update && brew trust dualface/tap && kander uninstall --yes && rm ~/.local/bin/kander && hash -r && brew install dualface/tap/kander`；若旧程序安装在其他位置，请将 `~/.local/bin/kander` 替换为实际路径）；若需手动安装，请下载对应架构压缩包并校验 `checksums.txt` 后运行 `./kander install`。Windows 请下载对应架构的 `kander-windows-<arch>.zip` 与 `checksums.txt`，校验 SHA-256 后解压并运行 `kander.exe install`。
   - 完整平台安装与权限边界见 [安装与权限边界](install-and-permissions.md#upgrades)。
3. **绝不自动删除原 `kanban/` 目录**：Kander v2 只会读取并导入快照到 `kander server`（`project.sqlite`），原有的 `kanban/` 目录会原样保留作为本地备份，待你在 v2 核对无误后再自行归档或删除。

## 升级后首次启动（TUI 一键导入或自动引导向导）

从 Kander 1.x 升级到 2.0（例如执行 `brew upgrade`）后，若直接在包含未导入 1.x `kanban/` 看板的项目目录运行裸 `kander`，Kander 会自动识别旧看板并跳过逐页安装向导、迁移向导与体检报告页，直接进入 TUI 弹出导入确认框：

- 按 **`y`**：自动完成必要的基础安装步骤、按需启动本机服务端并注册后台服务、导入 1.x 看板并绑定当前项目；导入完成后在确认框展示导入数量、配置备份路径（如有）、需要提交到启动分支的规则文件、活动卡的 `kander resume --base <SHA>` 接管命令及任何安装失败项，关闭后直接进入已导入的看板。
- 按 **`n`** 或 **`Esc`**：本次不导入（未绑定目录以退出码 `0` 退出并在终端输出 `kander migrate --from <目录>`；已绑定目录进入当前看板，下次启动仍会提示）。
- 按 **`x`**：在 `host.json` 写入不再提示记录，以后不再弹出。
- 按 **`o`**（仅首次 1.x 升级或 `v1_migration_pending` 为真时提供）：退出确认框并进入完整的交互式安装与三步迁移向导（适合选择远端服务端或自定义选项）。

导入成功后（或已绑定服务端看板已包含旧看板任务卡 ID 时），再次运行 `kander` 会直接进入看板，不再重复提示。若一键导入期间有安装步骤失败，确认框会列出失败项，下次启动将进入安装向导且不再提示导入；若安装步骤成功但导入失败，重新运行 `kander` 会直接回到确认框，不进入逐页向导。

当运行 `kander install`，或在不含未导入 1.x 看板的目录首次运行裸 `kander` 且尚未记录过 v2 安装但检测到 v1 痕迹（不含 v2 `server` 配置节的旧全局 `config.json`、旧版 `~/.agents/` 扁平规则、全局 Agent 规则注入或已退役的 `.kander/` 项目级安装）时，Kander 会自动串联完整交互式升级向导：

1. **基础安装与服务启动**：确认界面语言、服务端模式（在本机启动 `kander server` 或连接已有远端服务端）以及托管后台服务（`server` 和 `worker`）。首次 v1 升级期间，`doctor` 会自动修复全局 `config.json`（保留原文件备份）并清理旧版全局 Agent 规则注入，同时将当前仓库 `.kander/` 清理延后到迁移向导中由你决定。
2. **自动进入三步 v1 → v2 升级向导**（与独立命令 `kander migrate` 复用同一套向导）：
   - **第 1/3 步 · 配置迁移**：展示已保留的个人/模型设置、已折叠的执行档位、已清理的退役键与实际备份文件路径；若检测到 `config.json` 中仍有旧版 Schema v1 内联 `agents.<name>` 定义，提供「迁移并清理旧键 / 仅生成新文件 / 跳过」三种选项；并说明服务端 **项目策略（Project Policy）** 与本地配置的职责边界。
   - **第 2/3 步 · 导入旧版 v1 项目**：自动检测当前目录未绑定的 v1 `kanban/`，并循环支持「扫描指定父目录（最多向下 2 层，跳过符号链接，多选导入）」「手动输入单个项目路径」「完成/跳过」。
   - **第 3/3 步 · Kander v2 使用指引**：以当前界面语言展示 v1 → v2 核心变化、日常高频命令与文档入口。
3. **持久化状态与平滑退出**：
   - 向导完成或你在首次启动时主动取消后，Kander 会在 `host.json` 写入 `v1_migration_guided_at`，后续启动不再重复弹出。
   - 若在运行裸 `kander` 或 `kander install` 前先运行了 `kander list` 等普通子命令，自动版本刷新会在改写 1.x `config.json` 前记录 `v1_migration_pending`、改写前的配置摘要以及原始 1.x 备份路径到 `host.json`，确保后续向导第 1 步仍展示原始 1.x 备份与已折叠/已清理键。
   - 若向导运行中途被强杀或关闭终端（包括版本刷新已改写配置但向导尚未完成时），Kander 会保留 `v1_migration_pending` 以及同一份原始备份路径与修复前摘要，下次重新运行 `kander` 或 `kander install` 时自动衔接恢复。
   - 若当前目录已绑定到 v2 项目，结束后直接进入看板；若当前目录仍未绑定，则输出已迁移项目的 `cd <目录> && kander` 入口命令（或下一步提示）并以状态码 `0` 正常退出。

## 随时独立重跑：`kander migrate`

升级后任何时候，都可以独立运行顶层命令 `kander migrate`（无需当前目录已绑定项目）来继续迁移其他旧项目或重看使用指引：

```text
# 运行完整的三步交互式 v1 -> v2 迁移向导
kander migrate

# 非交互输出 v1 -> v2 使用指引（适合脚本或随时查阅）
kander migrate --guide

# 以结构化 JSON（{title, sections}）输出使用指引
kander migrate --guide --json

# 扫描指定父目录（最大深度 2）下的旧 v1 项目并多选导入
kander migrate --scan ~/works

# 直接导入并绑定单个指定的旧 v1 项目目录
kander migrate --from ~/works/demo-app
```

> 提示：不带 `--guide` 直接运行 `kander migrate --json` 会在产生任何副作用前以 `interactive_required`（退出码 `2`）拒绝。详见 [结构化 JSON 输出](json-output.md) 与 `rules/snippets/commands/migrate.md`。

## 配置迁移对照表

| 配置类别 | v1 存储方式 | v2 行为 | 你需要做什么 |
| --- | --- | --- | --- |
| 个人偏好（`language`、`launcher`、`tui.*`、`agents.<name>.config_dir`、`agents.claude.executor_code_mode`；本地 `agent_language` 作为回退） | 全局 `config.json` | 完整保留在全局 `config.json`（项目未设置 Project Policy 时以本地 `agent_language` 作为回退与初始值） | 无需手动操作。 |
| 执行档位（`kanban_agents.large`/`small`、`models.kanban.<agent>.large_*`/`small_*`） | 两档（`large` / `small`） | 四档（`routine` / `standard` / `hard` / `frontier`） | 修复时自动折叠（`large` → `hard`/`frontier`，`small` → `routine`/`standard`），原文件备份至 `config.json.bak.<timestamp>`。 |
| 退役配置键（`install_rules`、`rules`、`agents.<name>.install_rules`） | 控制全局规则写入 | 已退役（改为项目级 `kander init` 显式启用） | 修复时自动清理，原文件已备份。 |
| `config.json` 内联自定义 Agent（`agents.<name>.dialect`、`path`、`args` 等） | 内联 Schema v1 字段 | `~/.local/share/kander/agents/<name>.json` 独立 Schema v2 文件 | 在 `kander migrate` 第 1 步确认迁移，或稍后运行 `kander agent migrate`。详见 [Agent 定义](agent-definitions.md)。 |
| 本机审核配置（`review_mode`、`reviewers`、`combined_review`） | 本地配置 / 项目 overlay | 保留在各主机全局 `config.json` / 项目 overlay（不属于 Project Policy） | 无需手动操作，按主机本地保留。 |
| 团队/项目策略配置（`git.branch_mode`、`review_stages`、`agent_language`、`issue.result_on_done`） | 本地配置 / 项目 overlay | 服务端 **项目策略（Project Policy）**（`kander project policy show\|set`） | 绑定各项目时可自动从本地有效配置初始化（或运行 `kander project policy init`）。详见 [项目策略](project-policy.md)。 |
| 全局 Agent 规则注入（`~/.claude/CLAUDE.md`、`~/.codex/AGENTS.md`、`~/.cursor/rules/kander.mdc`、扁平 `~/.agents/*.md`、pi 扩展、`kander-leader` skill） | v1 写入全局目录 | `kander install` / `kander doctor` 自动清理；v2 不再修改任何 Agent 全局配置目录 | 在各仓库执行 `kander init` 并提交 `AGENTS.md`/`CLAUDE.md`。 |
| 已退役的项目级 `.kander/` 安装 | `.kander/bin/`、`.kander/rules/`、`.kander/config.json`、`.kander/share/terminals/` | 仅保留单机全局安装 | 在 `kander migrate` 中选择清理：允许的 `.kander/config.json` 键自动迁入 `.kander-config.json`，`.kander/share/terminals/*.json` 可选不覆盖复制到 `~/.local/share/kander/terminals/`，且**绝不执行**仓库内 `.kander/bin/kander`。 |

## 导入旧版 v1 项目

### 方式一：使用 `kander migrate` 交互式导入（推荐）

在 `kander migrate` 第 2 步（或直接执行 `kander migrate --scan <目录>` / `kander migrate --from <目录>`）：

1. 选择要迁移的项目（当前目录、父目录深度 2 扫描多选或手动输入路径；含符号链接的路径会先解析为真实路径，`kanban/` 自身为符号链接时拒绝导入）。导入当前目录时，向导会先用推断出的计划展示一个确认页（「导入」「修改选项」「跳过」）。
2. 确认项目名称（`^[A-Za-z][A-Za-z0-9_-]{0,127}$`）与绑定方式：
   - **绑定到 `origin` 远程仓库**（有安全 `origin` 时推荐）：支持多主机协同。
   - **仅本机绑定（`--local`）**：适用于单机仓库，或 `origin` 含多 URL / 凭据的场景。
3. 若检测到旧 `.kander/` 或 `.kander/share/terminals/`，按提示选择清理配置或复制自定义终端定义。
4. 选择是否自动将本地有效策略配置初始化为服务端 **Project Policy**。
5. 向导会自动探测本机运行中服务端的实际数据目录（兼容自定义 `--data` 端口）或上传至远端服务端完成导入，随后执行绑定（写入 `.kander-config.json`、登记 `host.json`、写入 `AGENTS.md`/`CLAUDE.md` 规则引用）。在本机服务器模式且没有可用服务管理器（或本机服务端尚未启动）且未被 `HostInstallPolicy` 禁用时，向导会在导入前沿用所选监听地址自动启动本机 `kander server`。
6. **处理未完成的旧版任务组**：若导入的 v1 看板包含未完成任务组（`unfinished_task_groups`），`kander migrate` 会输出与 `kander server import` 相同的提示与可复制给 Agent 的转换提示词（指向 `rules/snippets/legacy-group-conversion.md`），不阻塞导入或其他非任务组卡片（即使后续绑定失败也会输出）。
7. **按提示将规则文件提交到启动分支**（任务按 `git.branch_mode` 从 `develop` 或 `main` 启动，规则文件须提交到该分支；命令限定了 `--only`，不会把你此前暂存的其他代码一并提交）：

```text
cd /path/to/your-repo
git add -- AGENTS.md && git commit --only -m "chore: add Kander v2 project rules reference" -- AGENTS.md && git push
```

*（本机绑定模式无需 `&& git push`。）*

8. **核对并处理旧 `kanban/`**：运行 `kander` 或 `kander list` 确认所有历史卡片都在 v2 看板中后，再自行归档或移除保留在本地的旧 `kanban/` 目录。

### 方式二：手动命令行导入（适合脚本化或远端服务端上传）

```text
# 1. 导入旧版 v1 看板到 kander server（支持本机在线/离线及远端上传）
cd /path/to/your-repo
kander server import --project demo-app --from /path/to/your-repo/kanban --git-remote https://github.com/org/demo-app.git

# 2. 绑定当前仓库、写入 AGENTS.md/CLAUDE.md 规则引用并初始化 Project Policy
kander init --project demo-app
kander project policy init

# 3. 将规则文件提交到启动分支（main-develop 模式为 develop，main-only 模式为 main），确保新开任务 worktree 加载 Kander v2 规则
git add -- AGENTS.md && git commit --only -m "chore: add Kander v2 project rules reference" -- AGENTS.md && git push
```

离线导入、`--data`、`--skip-conflicts` 与远端上传详情见 [分布式服务端](distributed-server.md)。

## Kander v2 核心变化与日常速查

- **客户端-服务端 + Worker 架构**：看板持久化在 `kander server`（每项目独立 SQLite WAL 数据库），不再读写本地 `kanban/`；后台 `kander worker` 负责租约续期、主机心跳与多机派发。
- **项目级显式启用**：Kander 不再修改 `~/.claude`、`~/.codex` 等全局目录。每个仓库只需执行 `kander init --project <name>` 并提交 `AGENTS.md`/`CLAUDE.md`。
- **跨项目总览与 Web 看板**：在 TUI 中按 `p` 打开跨项目总览并切换项目，运行 `kander web` 打开浏览器看板，运行 `kander host list` 查看在线主机。
- **旧版进行中卡片（`working/` / `review/`）**：以 generation `0` 导入。如需使用新的 v2 Agent 会话接管，请指定 `--base <SHA>`（公共远端上可用的完整提交 SHA）并运行：

```text
kander resume --agent <agent> --base <SHA> --decision "user: take over v1 card" --message "Continue work" <task-id>
```

### 日常高频命令

| 命令 | 用途 |
| --- | --- |
| `kander` | 打开终端看板（按 `p` 切入跨项目总览） |
| `kander web` | 打开浏览器 Web 看板界面 |
| `kander init --project <name> [--local]` | 绑定仓库到 v2 并写入 `AGENTS.md`/`CLAUDE.md` 规则引用 |
| `kander migrate [--guide] [--scan <dir>] [--from <dir>]` | 继续迁移其他旧项目或重看使用指引 |
| `kander project policy show \| set \| init` | 查看或更新服务端项目策略（Project Policy） |
| `kander doctor` | 检查安装健康度、规则、服务与可用 Agent |
| `kander service status` | 查看托管 `server` 与 `worker` 后台服务状态 |
| `kander host list` | 查看各主机在线状态与已登记仓库 |

完整 v2 从零上手教程见 [快速开始](getting-started-cn.md)。

## 常见问题排查与回滚

- **导入提示 `board_rejected`（冲突或源卡校验失败）**：
  - 向已有项目合入时，`kander migrate` 会提供 `--skip-conflicts` 重试选项（保留目标已有卡片，并输出新增数量与跳过的冲突卡 ID）。
  - 若源卡片格式不合规，修复 `kanban/` 下对应文件后重新执行提示的 `kander server import ...` 或 `kander migrate --from <项目目录>`。
- **本机目标服务端不可达或启动失败**：
  - 当目标指向本机默认配置的服务端、没有可用服务管理器且未被 `HostInstallPolicy` 禁用时，`kander migrate` 会在导入前沿用已选监听地址自动启动 `kander server`；若启动失败，会输出失败原因和 `kander migrate --from <项目目录>` 重试命令，且不影响其余项目。
  - 若项目 overlay 指向另一处尚未启动的本机回环地址（或嵌入方通过 `HostInstallPolicy` 禁用了服务端），`kander migrate` 会拒绝静默写入默认数据目录。请先启动目标服务端（`kander server start` 或检查 `kander service status`），再运行 `kander migrate --from <项目目录>`。
- **含 `working/` 或 `review/` 活动卡时选择 `--local` 被提示受限**：
  - 服务端在存在 `working/` 或 `review/` 活动卡（目录卡或单文件卡）时会以 `binding_busy` 拒绝 `--local` 绑定。请改选 `origin` 绑定，或先跳过待卡片移出 `working/` 和 `review/` 后再运行 `kander migrate --from <项目目录>`。
- **同名项目已绑定到其他仓库**：
  - `kander migrate` 会在导入前只读检查服务端绑定，拒绝跨仓库误导入到已有看板。请更换项目名或先运行 `kander project show <name>` 核对。
- **`PATH` 中同时存在多个 `kander`（例如 Homebrew 与 `~/.local/bin/kander`）**：
  - 运行 `kander doctor` 列出全部路径并清理旧副本。
- **回滚到 Kander 1.x**：
  - 由于 v2 从不删除原 `kanban/` 目录且在修改 `config.json` 前自动备份（`config.json.bak.<timestamp>`），随时可恢复备份配置、运行 `kander uninstall` 并重装 1.x，原有 v1 看板数据不会丢失。
