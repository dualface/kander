<div align="center">

<img src="docs/images/kander-icon.svg" alt="Kander logo" width="128">

# Kander

规则驱动的多 Agent 并行开发工具：独立审查门禁、任务自动接力，一个看板管理所有项目与多台主机。

[English](README.md) | **简体中文** | [日本語](README-JA.md) | [한국어](README-KO.md)

</div>

[![Kander - 多 AI Agent 的看板调度](docs/star-please.png)](https://github.com/dualface/kander)

> **从真实工程中诞生**
>
> 自 2026 年 8 月起，[QuickTUI](https://quicktui.ai/) 就在生产开发中使用 Kander。实际遇到的代码冲突、并发竞争和复杂缺陷推动了 Agent 调度、独立审查和崩溃恢复机制的改进。
>
> 截至 2026 年 12 月 26 日，一台 Kander 2.0 服务端托管了 **17 个项目、5,544 张任务卡**。其中 QuickTUI 看板累计完成 **3,235 张**。[各项目数据与统计口径](docs/production-stats-cn.md)
>
> | 累计完成 | 近 7 天完成 | 近 30 天完成 |
> | --- | --- | --- |
> | **5,373 张**（96.9%） | **743 张** | **2,031 张** |
>
> 截至 2026 年 10 月 29 日，v1 实战研究覆盖 5 个项目、**2,477 张**已完成任务卡和 **2,865 次**独立审核。**51%** 的审核批次发现了必须处理的问题。[历史审核与模型数据](docs/production-stats-cn.md)
>
> 深入阅读：[Kander 生产实践回顾](docs/KANDER_PRODUCTION_RETROSPECTIVE_CN.md) ｜ [完整分析报告（英文深度分析）](docs/KANDER_PRODUCTION_RETROSPECTIVE_FULL_EN.md)

![Kander 工作流](docs/workflow-cn.svg)

### 核心特性

- **独立审查门禁与灵活审查模式**：执行与审查分离，支持独立审查（`PMQA` / `Security`）、首轮合并审查（`combined`）以及执行 Agent 自审（`self`），在合并前拦下逻辑缺陷、状态机问题与假绿测试。
- **任务自动接力与并行调度**：按 `DIFFICULTY` / `RISK` / `SCALE` 评估任务，并按四档难度（`routine` / `standard` / `hard` / `frontier`）分配不同模型；通过前置依赖（`PREREQUISITES`）与共享工作树接力（`HANDOFF_TO`）串联多张任务卡，授权后按顺序自动启动；并行任务通过 Git Worktree 隔离并执行分支重叠检查。
- **多机协同与跨项目看板**：一台 `kander server` 托管所有项目的看板数据，多台主机运行 `kander worker` 协同执行（启动任务时可指定运行主机）；同时提供终端看板（`kander`，按 `p` 查看跨项目进行中任务）与本地浏览器看板（`kander web`）。
- **多 Agent 生态、事件钩子与 GitHub 集成**：内置 10 个主流编码 Agent 并支持自定义 Agent 插件（`kander agent`）与多种终端后端（`herdr-core` / `herdr` / `luvus` / `tmux` / `dsh`）；提供持久化事件流（`kander event`）与 Webhook / Exec CLI 钩子（`kander hook`）；复用本机 `gh` 凭据直接在看板内浏览、导入并同步 GitHub Issue。
- **脚本与自动化友好**：绝大多数命令支持全局 `--json` 输出、`-` 标准输入与 `--schema` 参数自发现，同时提供稳定的 HTTP `/api/v1` 接口。

## 1. 快速开始

运行需要 Git，以及至少一个内置 Agent（`Codex`、`Claude`、`Grok`、`Cursor`、`Pi`、`Devin`、`OpenCode`、`Kimi`、`Droid`、`Antigravity (agy)`）或自定义 Schema v2 Agent 插件。

**macOS** — 使用 Homebrew 安装（预发布版使用 `kander-beta`）：

```sh
brew install dualface/tap/kander
# 如需体验预发布版：
# brew install dualface/tap/kander-beta

kander
```

**Linux** — 直接下载二进制：

```sh
ARCH=$(uname -m); [ "$ARCH" = x86_64 ] && ARCH=amd64; [ "$ARCH" = aarch64 ] && ARCH=arm64
curl -fsSL "https://github.com/dualface/kander/releases/latest/download/kander-linux-${ARCH}.tar.gz" | tar xz

./kander
```

**Windows** — 使用 WinGet（`winget install Dualface.Kander`，预发布版为 `Dualface.Kander.Beta`）安装，或从 [Releases](https://github.com/dualface/kander/releases) 下载 `kander-windows-amd64.zip` / `kander-windows-arm64.zip` 解压后运行 `kander.exe`。

首次启动若尚未安装，会进入交互向导。安装完成后即可使用。从 Kander 1.x 升级的用户，在旧项目目录直接运行 `kander` 会弹出旧看板一键导入框，或进入交互式升级向导完成配置迁移与项目绑定（后续也可随时运行 `kander migrate` 重跑）；详见 [Kander 2.0 更新内容](docs/whats-new-2.0-cn.md) 与 [从 Kander 1.x 升级到 2.0 指南](docs/upgrade-v1-to-v2-cn.md)。

4 步上手：

1. 在项目 Git 仓库中运行 `kander init --project <项目名>` 绑定服务端项目，并按提示提交生成的 `AGENTS.md`（或 `CLAUDE.md`）规则入口文件。
2. 新建一个 Agent 会话讨论需求，明确目标与验收条件（推荐使用 Agent 的 Plan 模式）。
3. 任务确认后，Agent 会创建任务卡并询问是否按看板流程启动（也可一次规划多张带依赖或接力关系的任务卡），确认后自动启动执行。
4. 运行 `kander` 打开终端看板（或 `kander web` 打开本地浏览器看板）查看进度与跨项目总览：

```sh
kander
```

![终端看板](docs/kanban-screenshot-01.png)

> 上图看板内容来自我的真实项目 [https://quicktui.ai](https://quicktui.ai/)。QuickTUI 是一个远程操作电脑上各种 Agent 的工具，支持 iOS/Android/macOS/Linux/Windows，免费使用。

### 终端看板快捷键

| 按键              | 说明                                      |
| ----------------- | ----------------------------------------- |
| `Enter`           | 查看任务详情，支持 Vim 模式浏览                     |
| `m`               | 任务操作菜单（启动、移动、归档）                    |
| `p`               | 打开跨项目进行中任务总览（按 `Enter` 快速切换）     |
| `g`               | 打开 GitHub Issues 浮层（查看与一键导入）           |
| `c`               | 调起独立 Chat 会话（即时讨论，不占卡片）            |
| `o`               | 打开选项与流程设置面板                              |
| `y`               | 复制选中卡片的任务 ID                               |
| `/`               | 过滤/搜索卡片                                       |
| `r`               | 手动刷新看板数据                                    |
| `w` / `u` / `?`   | 查看 2.0 更新内容（`w`）、升级指令（`u`）或帮助（`?`） |

进阶阅读：[Kander 2.0 更新内容](docs/whats-new-2.0-cn.md) | [Kander 2.0 入门指南](docs/getting-started-cn.md) | [如何高效推进任务](docs/how-to-advance-tasks-efficiently-cn.md) ([PDF 幻灯片](docs/how-to-advance-tasks-efficiently-cn.pdf))。

## 2. 常用命令

- `kander`：打开交互式终端看板。
- `kander web [--listen ADDR] [--allow-host NAME]... [--no-open]`：启动本地 Web 看板（看板、跨项目 `Projects` / `In flight` 总览、GitHub Issues、设置、工作流视图、Doctor、Agents 与 Hooks 管理）。默认只监听本机回环地址；可用 `--listen` 开放给可信的局域网、Tailscale 或 VPN 网络，用 `--allow-host` 允许更多主机名访问。连接是明文 HTTP，不要暴露在公网服务器上。
- `kander init --project <项目名> [--local]`：将当前 Git 仓库绑定到服务端项目，并写入项目规则入口文件（`AGENTS.md` / `CLAUDE.md`）。
- `kander doctor`：检查并修复环境依赖、Agent 与 Hook 定义、启动器、后台服务与配置。
- `kander migrate [--guide] [--scan <dir>] [--from <project-dir>]`：运行或重新运行 Kander 1.x → 2.0 升级向导（配置迁移摘要、旧版 `kanban/` 项目批量扫描导入与绑定、2.0 使用指引；`--guide` 可直接输出指引并支持 `--json`）。
- `kander project <list|show|rename|rebind|policy>`：查看服务端项目列表与详情（支持离线 `list --data <DIR>`）、项目改名、仓库重绑及管理服务端项目策略。
- `kander agent <list|show|check|migrate>`：列出内置与自定义 Agent 定义、导出 JSON（`show [--builtin] <name>`）、运行定义与发现探针检查（`check [--probe-discovery] <name>`），或迁移旧版 `config.json` Agent 配置。
- `kander hook <list|show|check|test|deliveries|retry|replay|reload>`：管理 `kander server` 与 `kander worker` 上的 Webhook / Exec CLI 事件钩子、查看投递历史、运行测试（支持 `test --event-file -` 与 `--schema`）以及重放历史事件。
- `kander event <list|tail>`：查询历史看板事件（`list`）或以文本/NDJSON 实时跟踪事件流（`tail`）。
- `kander server <start|stop|restart|status|import|export|maintain|retirement|gc>`：运维后台看板服务端，支持 1.x 看板导入、只读目录导出、退役状态检查与离线维护。
- **自动化与脚本支持**：除交互式 `kander`、`web`、`worker`、`service run` 以及不带 `--guide` 的 `kander migrate` 外均支持全局 `--json` 输出；单文件输入支持 `-` 有界读取 `stdin`，JSON 输入命令支持无项目绑定的 `--schema` 自发现。

## 3. GitHub 集成

把项目关联到 GitHub 仓库需要 [GitHub CLI](https://cli.github.com/)（`gh`）。Kander 不会索要、读取或保存 token，只复用 `gh` 已管理的凭据。

在终端看板中按 `g`（或在 `kander web` 中打开 `Issues` 页面）即可浏览、导入并同步 GitHub Issue。

## 4. 常见问题 (FAQ)

#### Q: 如何将任务卡交给不同的 Agent 继续推进？

**A:** 停止正在处理该任务卡的 Agent，启动新的 Agent，然后要求它接手并继续推进任务卡 `TASK-ID`（将 `TASK-ID` 替换为具体任务卡 ID 即可）。在终端看板中选中任务卡按 `y` 键可直接复制任务卡 ID。

#### Q: 如何在共享工作树上串联多张任务卡连续交接？

**A:** 在前驱卡的 `spec.md` 中通过 `HANDOFF_TO` 声明唯一后继，再使用 `kander start plan` 预览并用 `kander start authorize` 显式授权自动推进；执行中可通过 `kander start status`、`kander start recover` 和 `kander start report` 查看状态、恢复或读取报告（详见 [线性共享工作树交接契约](docs/handoff-contract.md)）。

#### Q: 如何搞清楚未完成任务的状态？

**A:** 直接打开 `kander`（按 `p` 查看所有项目的进行中任务）或 `kander web` 的 `In flight` 视图，也可以在任意已加载 Kander 规则的 Agent 会话里直接询问未完成任务卡的进展。

## 5. 搭配 ste-zh，任务汇报一眼看懂

推荐把 Kander 和 [ste-zh](https://github.com/dualface/ste-zh) 一起用。ste-zh 是一个 Agent skill，让 Agent 按 ASD-STE100（简化技术英语）的原则，用中文汇报结果。

作者日常用 Kander 时搭配 ste-zh，任务汇报的效果非常理想。Kander 的完成报告本来就要求如实记录验证结果；ste-zh 让每一条回复都容易读：

- 第一句写结论；
- 状态词固定，例如「已完成」「未验证」「阻塞」；
- 每个结论都写明是否验证，以及怎样验证；
- 需要你决定时，列出编号选项。

多张卡并行跑的时候，每份汇报几秒钟就能读完：哪些完成了，哪些没验证，哪些等你拍板。

推荐用 [`skills`](https://github.com/vercel-labs/skills) CLI 安装，支持 Claude Code、Cursor、Codex 等 Agent，会自动装到 `ste` 目录：

```bash
# 全局安装（所有项目通用）
npx skills add dualface/ste-zh -g

# 只为 Claude Code 安装
npx skills add dualface/ste-zh -g -a claude-code
```

也可以手动克隆到 Agent 的 skills 目录，目录名必须是 `ste`。Claude Code 全局安装：

```bash
git clone https://github.com/dualface/ste-zh.git ~/.claude/skills/ste
```

安装后在会话里输入 `/ste` 开启；也可以把「每个会话开始时加载 ste skill」写进全局规则，让每个会话默认开启。

## 6. 进阶文档

- [Kander 2.0 更新内容](docs/whats-new-2.0-cn.md)（[繁體中文](docs/whats-new-2.0-tw.md)）
- [Kander 2.0 入门指南](docs/getting-started-cn.md)
- [从 Kander 1.x 升级到 2.0 指南](docs/upgrade-v1-to-v2-cn.md)
- [1 人 + 6 个 Agent](docs/one-developer-six-agents-cn.md)
- [多模型路由指南](docs/multi-model-routing-cn.md)
- [本地 Web 看板（`kander web`）](docs/web-ui.md)
- [Agent 定义与插件体系](docs/agent-definitions.md)
- [事件驱动 Hook 与事件流（`kander hook` / `kander event`）](docs/event-hooks.md)
- [结构化 JSON 输出、`stdin` 与 `--schema`](docs/json-output.md)
- [分布式服务端与 HTTP `/api/v1`](docs/distributed-server.md)
- [审查机制与完成门禁](docs/review-disposition-cn.md)
- [卡片事务与崩溃恢复](docs/card-transactions-cn.md)
- [终端后端与容器定义](docs/terminal-backend-cn.md)
- [线性共享工作树交接契约](docs/handoff-contract.md)
- [任务组与编排退役指南](docs/group-retirement.md)
- [GitHub Issue 导入与结果协议](docs/github-issue-import-cn.md)

## 7. 许可

本项目使用 MIT License，见 [LICENSE](LICENSE)。

## 8. 更新日志

发布说明见 [CHANGELOG.md](CHANGELOG.md)。

## 9. 作者的其他项目

欢迎体验作者 [dualface](https://dualface.dev/) 的其他项目：

- [Ullage](https://github.com/dualface/ullage-cli)：本地守护进程 + CLI，查看 Claude、ChatGPT、Grok、Cursor 等订阅的用量。
- [ste-zh](https://github.com/dualface/ste-zh)：让 Agent 按 ASD-STE100 原则用中文汇报结果，结论先行、状态词固定、写明是否验证。
- [ask-user-question](https://github.com/dualface/ask-user-question)：让 Agent 请用户决定时调用结构化提问工具，工具不可用时按固定编号格式列选项。
- [QuickTUI](https://quicktui.ai/)：手机上的完整终端，适用于任何编码 Agent。自托管直连，单台主机免费。
