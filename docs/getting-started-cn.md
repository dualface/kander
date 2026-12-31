# Kander 2.0 入门指南：从零跑通一次多 Agent 并行开发

**简体中文** | [日本語](getting-started-ja.md) | [한국어](getting-started-ko.md)

很多人第一次用 AI 写代码，体验都很像：开一个对话框，让模型一口气把整个项目写出来。

写一个小脚本还行。项目稍微大一点，问题就会接连冒出来：

- 改了后面，坏了前面。
- 测试全绿，但功能不对。
- 同时开两个窗口让 AI 干活，结果互相覆盖代码。

[Kander](https://github.com/dualface/kander) 就是用来解决这些问题的。它本身不写代码，是一套**强规则驱动的多 Agent 看板调度系统**。它把需求拆成带验收条件的任务卡，在隔离的 Git Worktree 里并行执行，用独立的审核 Agent 做交付门禁，最后按顺序合回主干。

Kander 2.0 采用了客户端-服务端架构。本机（或局域网内）运行一个常驻的 `kander server`，统一管理看板和任务认领。客户端和后台 worker 负责拉起 Agent、管理 Worktree 和同步 Git 状态。

这篇文章用一个从零开始的 Web 待办（Todo）应用作为例子，走一遍 Kander 2.0 的完整流程。后端用 Python，前端用原生 JS，不用复杂的前端构建工具。

**目录**

- [你需要准备什么](#你需要准备什么)
- [创建项目](#创建项目)
- [安装 Kander](#安装-kander)
- [用顶级模型做规划](#用顶级模型做规划)
- [写一份能验证的计划](#写一份能验证的计划)
- [看卡片跑起来](#看卡片跑起来)
- [审核循环](#审核循环)
- [并行运行卡片](#并行运行卡片)
- [交付](#交付)
- [Kander 适合什么场景，不适合什么场景](#kander-适合什么场景不适合什么场景)

---

## 你需要准备什么

开始之前，确认你的电脑上具备下面几样东西：

1. Git 和一个远程仓库（本例使用 `origin`）
    - 配置好基本的 `git config user.name` 和 `git config user.email`。
    - 准备一个空的远程 Git 仓库，比如 GitHub、GitLab 或自建 Git 服务。
    - 本例通过 `origin` 同步任务提交和审核证据。只在本机开发时，Kander 2.0 也支持用 `kander init --local --project todo-demo` 绑定本地仓库。
2. 至少一个编码 Agent CLI
    - Kander 内置 10 个主流 CLI Agent 定义（Claude Code、Codex、Grok、Cursor、Pi、Devin、Droid、Kimi、OpenCode、Antigravity/`agy`），并支持通过 Schema v2 自定义更多 Agent 插件（`kander agent`）。确保你已经登录，并能在终端里正常跑通至少一个。
    - **强烈建议准备两个不同厂商的 Agent 或模型。** 写代码和审代码尽量不用同一家，这样盲区不重叠。规划阶段用顶级模型，简单的执行卡可以交给更快的模型。
3. tmux（推荐）
    - Kander 用它在独立的 tmux 窗口里并行拉起多个 Agent，你也可以随时切过去旁观或接管。
    - macOS 通过 Homebrew 安装：

        ```bash
        brew install tmux
        ```

4. Python 3.11+
    - 本文示例使用 Python（后端 + `ruff` 代码检查 + `pytest` 测试 + 标准库 `sqlite3`）和原生 HTML/CSS/JS（前端零构建依赖）。推荐安装 `uv`，或者直接使用自带的 `python3 -m venv`。

---

## 创建项目

先在本地建一个空仓库，做好初始提交，并关联到远程仓库 `origin`。

```bash
mkdir todo-demo && cd todo-demo
git init -b main
```

写一个最简单的 `README.md` 和 `.gitignore`，完成第一次提交并推送到远程仓库：

```bash
echo "# Todo Demo" > README.md
cat <<'EOF' > .gitignore
.venv/
__pycache__/
*.pyc
*.db
data/
EOF

git add README.md .gitignore
git commit -m "chore: initial commit"

# 替换为你自己的远程仓库地址（必需）
git remote add origin git@github.com:<your-name>/todo-demo.git
git push -u origin main
```

> 本例采用远程仓库模式，请先执行 `git remote add origin` 和 `git push`。任务卡会基于已推送的提交创建独立的 Git Worktree 和任务分支。

---

## 安装 Kander

### 1. 安装二进制文件

macOS（Homebrew）：

```bash
brew install dualface/tap/kander
```

Linux：

```bash
ARCH=$(uname -m); [ "$ARCH" = x86_64 ] && ARCH=amd64; [ "$ARCH" = aarch64 ] && ARCH=arm64
curl -fsSL "https://github.com/dualface/kander/releases/latest/download/kander-linux-${ARCH}.tar.gz" | tar xz
```

Windows：

使用 WinGet（`winget install --id 9PP6KKPM43KV -e --source msstore`），或前往 [GitHub Releases](https://github.com/dualface/kander/releases) 下载 `kander-windows-amd64.zip` / `kander-windows-arm64.zip` 解压后运行 `kander.exe`。

> 如果本机之前通过 Homebrew 装过 Kander 1.x，运行 `brew update && brew trust dualface/tap && brew upgrade dualface/tap/kander && hash -r` 即可升级；如果之前装过预发布版 `kander-beta`，先执行 `brew uninstall kander-beta && hash -r`，再安装 `dualface/tap/kander`。

### 2. 运行安装向导

安装好二进制后，执行：

```bash
kander install
```

向导会引导你完成几项基础设置：

- 选择界面语言。
- 将内置规则文件释放到 `~/.agents/kander/`。Kander 2.0 不会修改各个 Agent 的全局配置文件。
- 选择服务模式。本机单人使用直接选“在本机安装服务”，默认监听 `127.0.0.1:7878`，并注册本地的 server 和 worker 服务。

安装完成后，顺手跑一次体检，确认 Kander 检测到了你的 Agent 和终端启动器：

```bash
kander doctor
```

### 3. 在项目中初始化 Kander

回到刚才创建的 `todo-demo` 目录，启动一个 tmux 会话。如果已经在项目目录里，跳过第一行。

```bash
cd todo-demo
tmux new -s todo-demo
```

后面的 `kander` 操作都建议留在这个 tmux 会话里，这样每个 Agent 都会自动开在当前会话的新窗口中。

进入 `todo-demo` 会话后，执行初始化命令，把当前仓库绑定到 Kander server 上的一个项目：

```bash
kander init --project todo-demo
```

这一步会做四件事：

1. 在 `kander server` 上注册 `todo-demo` 项目，并绑定当前仓库的 `origin` 地址。Kander 2.0 不再在项目目录下生成本地 `kanban/` 目录，看板数据统一由服务端托管在各项目的 `project.sqlite` 数据库中。
2. 在项目根目录写入稀疏配置文件 `.kander-config.json`，记录项目绑定信息。
3. 写入项目规则入口引用：在 `AGENTS.md` 中添加指向 `~/.agents/kander/KANDER-AGENTS.md` 的引用。如果项目已有 `CLAUDE.md`，也会按对应格式处理。
4. 预览本机当前生效的四项项目策略配置（`git.branch_mode`、`review_stages`、`agent_language`、`issue.result_on_done`，其中 `git.branch_mode` 默认为 `main-develop`），输入 `y` 确认上传为项目策略版本 1（也可稍后运行 `kander project policy init`）。练手项目可切换为 `main-only` 让任务分支直接合入 `main`，初始化完成后执行 `kander project policy set git.branch_mode main-only`（或在看板按 `o` →「流程设置」修改）即可。

**记得提交。** `kander init` 不会自动执行任何 Git 写操作。你需要手动把生成的规则入口提交到仓库。`kander init` 的输出会列出它改动的文件。如果其中有 `CLAUDE.md`，也要一起加进 `git add`：

```bash
git add AGENTS.md .kander-config.json
git commit -m "chore: initialize kander project rules"
git push
```

这一步很关键。之后 Kander 启动任务卡时，会检查基线提交里是否包含项目规则引用，确保每个隔离出来的 Worktree 都能自动加载 Kander 规则。

### 4. 配置对话、执行与审核模型

运行 `kander` 打开终端看板。首次进入空白看板时会弹出欢迎提示，按 `Esc` 关闭弹窗，再按 `o` 打开选项面板：

![初次打开 Kander 终端看板](images/getting-started/01-welcome.png)

在选项面板里，按自己的订阅情况配好三类模型：

- 对话模型：讨论需求和创建任务时使用的 Agent 和模型。
- 执行模型：执行任务时使用的 Agent 和模型。
- 审核模型：审核任务成果时使用的 Agent 和模型。

![配置任务执行与对话模型](images/getting-started/02-execution-models.png)

> 注：截图来自早期 beta 版本（旧的两档布局）；Kander 2.0 在「任务执行与模型」页按 `DIFFICULTY` 提供 `frontier` / `hard` / `standard` / `routine` 四档执行配置，以及对话 Agent 与启动器设置。

任务按难度（`DIFFICULTY`）、风险（`RISK`）和范围（`SCALE`）三轴评估，而不只看改动的文件数。执行阶段按 `DIFFICULTY` 分为 `routine` / `standard` / `hard` / `frontier` 四个档位路由到对应的 Agent 与模型；审核阶段按派生的 `SIZE`（Large / Small）控制流程。`SIZE` 仅由 `DIFFICULTY` 和 `SCALE` 派生：当 `DIFFICULTY` 为 `hard` / `frontier` 或 `SCALE` 为 `L` 时派生为 `large`，其余为 `small`；`RISK` 不影响 `SIZE`。拿不准时取高一档的原则**仅适用于 `RISK`**，`DIFFICULTY` 和 `SCALE` 只按具体条件判定。常见三轴示例：

- `DIFFICULTY`（`hard` / `frontier`）：涉及并发、重试、状态机或跨模块不变量（`hard`）；建卡时设计尚未定型或需研究实验（`frontier`）。
- `SCALE`（`M` / `L`）：跨越多个模块且存在先后依赖或数据迁移（`M`）；分阶段推进或含发布/回滚计划（`L`）。
- `RISK`（`high` / `critical`）：新增或修改跨模块、跨进程的协议或接口、持久化状态与兼容性（`high`）；涉及认证、凭据等安全边界或不可逆数据变更（`critical`）。

审核默认按角色分为两个阶段（也可在「审核与模型」页或配置中按大/小卡分别将 `review_mode.large` / `review_mode.small` 设为 `combined` 合并为单次审核；各审核阶段的开关 `review_stages` 支持 `auto`、`required`、`skip` 以及由执行 Agent 自审的 `self`）：

- PMQA：关注任务结果是否对齐了任务目标，发现错漏都会提出来。
- Security：关注代码实现的安全问题，以及被外部攻击的风险点。

![配置审核角色与模型](images/getting-started/03-review-models.png)

> 注：截图来自早期 beta 版本；Kander 2.0 的「审核与模型」页已按大/小卡增加「审核模式」（`review_mode`：`separate` / `combined`），而 `review_stages`（`auto` / `required` / `skip` / `self`）在独立的「审核环节」页配置并由服务端项目策略同步。

举例来说，可以用旗舰强模型（如 `opus-5.5-high`）讨论需求和创建任务，执行阶段按难度档位分别搭配强模型与快模型（如 `gpt-6.2-sol-high`），审核阶段用不同厂商的模型做交叉审核（如 PMQA 用 `opus-5.5-medium`，Security 选擅长安全分析又不过度阻断的模型）。具体模型名以当前可用模型为准。

---

## 用顶级模型做规划

很多人在用 AI 开发时习惯反过来：随手扔一句模糊需求让便宜模型开工，出了一堆 bug 再换强模型救火。

在 Kander 的工作流里，**把最好的模型花在规划阶段是最划算的。**

规划阶段要做对两件事：

1. 划清模块边界：接口和分层定稳了，后面的实现卡就能各自独立推进，不会互相踩脚。
2. 拆出正确的依赖关系：哪些任务必须串行，哪些任务可以并行，全靠这一步定下来。

在 `todo-demo` 目录下启动 `kander` 看板，然后按 `c` 打开对话框，把下面这段提示词发给它：

```text
我们要从零做一个 Web 待办应用（Todo App）：
- 技术栈：Python 3（FastAPI 或标准库，ruff 做 lint，pytest 做测试）+ 原生 HTML/CSS/JS 前端（不做前端打包构建）。
- 演进路线：先搭脚手架和 lint → 再做纯前端基础界面（无后端、无持久化）→ 再加 Python 后端把列表存成纯文本 → 再把后端存储迁移到 SQLite → 同时给界面换一套现代风格的主题。

请先不要写代码，帮我设计清晰的目录分层和任务卡划分：
1. 表现层、逻辑层和数据层必须完全分离，每层用独立文件承载。
2. 明确各张任务卡的依赖关系，并标出哪些任务卡可以安全并行、为什么不会文件冲突。
3. 为每张任务卡列出可执行的验收清单。
```

然后按 `Ctrl+S` 启动 Agent 并开始讨论。

![按 c 打开对话框并输入规划提示词](images/getting-started/04-chat-prompt.png)

规划五张卡片：卡片 1 搭建骨架，卡片 2 定义接口；卡片 3 和卡片 4 都修改存储层，按依赖顺序串行；卡片 5 等卡片 2 交付接口后即可与存储路线并行推进。参见[规划与启动授权](handoff-contract.md)。

对于技术细节，比如只用标准库、SQLite 稳定后是否清理纯文本实现，模型会主动列出来让你拍板。你只需简短回复确认：

![确认技术细节与实现偏好](images/getting-started/06-plan-confirm-details.png)

> 注：早期 beta 截图中提到的任务组（`G1`/`G2`）已在 Kander 2.0 退役；现在的多卡规划直接通过卡片的 `PREREQUISITES` 与 `HANDOFF_TO` 声明依赖和接力顺序。

之所以能这样拆，全靠卡片 2 提前把三层目录边界约束好了：

```text
todo-demo/
├── app/
│   ├── server.py      # Python HTTP 服务（静态资源 + 后续 API 路由）
│   └── storage.py     # 后端存储抽象（卡片 3 纯文本 → 卡片 4 SQLite）
├── web/
│   ├── index.html     # 表现层：页面结构
│   ├── styles.css     # 表现层：视觉主题（卡片 5 主战场）
│   ├── ui.js          # 表现层：DOM 渲染与事件绑定
│   ├── logic.js       # 逻辑层：待办业务规则与状态流转
│   └── store.js       # 数据层：前端存储适配器（内存 → HTTP API）
└── tests/             # pytest 测试
```

---

## 写一份能验证的计划

拆完卡片只是第一步。在 Kander 里，任务卡不是给人看的备忘录，而是执行 Agent 和审核 Agent 共同遵守的契约。

如果卡片里只写“做一个基础 Web 界面”，执行 Agent 可能会自由发挥，审核 Agent 也无从判断到底算不算合格。

我把它叫作**能验证的计划**。每张卡至少要写清楚四件事：

1. 范围边界（做什么 + 不做什么）：把“不做什么”写死，防止 Agent 顺手越界，提前改了下一张卡的地盘。
2. 模块与文件边界：划清这张卡允许修改哪些文件、禁止修改哪些接口签名。
3. 可执行的验收清单：把“体验良好”换成可复现、可断言的具体行为。
4. 固定的校验命令：每张卡必须跑通统一的 lint 和测试命令（如 `ruff check .`、`pytest`），并留下真实输出。

以卡片 2 为例，一份扎实的任务卡正文大致长这样：

```markdown
## 目标

实现基础 Web 待办界面，支持添加、完成/取消完成、删除待办事项。
表现层、逻辑层和数据层完全分离，为后续接入后端与更换主题留出清晰边界。

## 范围与边界

- 允许修改：`web/index.html`、`web/styles.css`、`web/ui.js`、`web/logic.js`、`web/store.js`、`tests/`
- 明确不做：不写任何后端持久化接口，不使用 `localStorage` / `sessionStorage`，只用内存存储。
- 分层约束：
    - `web/ui.js` 只负责 DOM 渲染与事件绑定，不得直接操作底层数组或存储细节。
    - `web/logic.js` 只依赖 `store.js` 暴露的异步接口（`list()` / `add(title)` / `toggle(id)` / `remove(id)`），不出现任何 DOM API。
    - `web/store.js` 先提供内存实现，保持异步方法签名，方便卡片 3 无缝切换为 HTTP 请求。

## 验收清单

- [ ] 输入非空标题并提交，列表新增一条待办，输入框清空。
- [ ] 输入空字符串或纯空格时禁止创建，页面不出现空白条目。
- [ ] 点击完成可切换完成状态，再次点击可取消完成，不影响其他条目。
- [ ] 点击删除后条目立即移除，剩余计数同步更新。
- [ ] 静态检查确认 `web/logic.js` 中无 `document` / `window` 调用，`web/ui.js` 中无直接存储读写。

## 验证命令

- `ruff check .` 通过
- `pytest` 通过（含静态文件服务与分层接口契约校验）
- 本地启动服务后，按验收清单逐项验证添加、空输入拦截、完成切换、删除
```

再对照看卡片 5（现代风格主题）的文件边界。卡片 5 里写明：

> 只修改 `web/styles.css` 与 `web/index.html` / `web/ui.js` 的样式类名和布局结构，不改动 `web/logic.js`、`web/store.js` 与 `app/`。

卡片 3、4 只动 `app/` 与 `web/store.js`。这样两边就解耦了。

和模型把计划敲定后，加载了 Kander 规则的 Agent 会先给出标准的任务执行选项让你拍板，不会直接冲上去改代码：

1. 确认计划并走看板流程（建卡后由当前会话亲自认领并执行）。
2. 确认计划并走看板流程（建卡并授权 Kander 按依赖自动拉起各卡执行 Agent）。
3. 确认计划并走看板流程（只建卡并留在“待办池”，等你下令再启动）。
4. 确认计划，跳过看板直接在当前会话修改。

选 2 时，可以先预览依赖关系并对选中的卡片一次性授权；前置依赖就绪后，主机将按序自动调度启动后续卡片。

> 选 1 到 3 都会创建任务卡，并出现在任务看板上。为了教程效果，不要选 4。

选好执行方式后，Agent 会创建任务卡并对每张卡做一遍自审；若卡片满足独立审卡条件（`DIFFICULTY: frontier`、`SCALE: L`、`RISK: critical` 或需求卡），还会追加一次独立审卡。

即便是顶级模型，一次写出来的计划也可能有疏漏。从实践看，走一遍审核有明显改进。一次审核未必能发现所有问题，但反复审核计划本身的边际收益不高。执行过程中暴露出来的问题，后续也有机会修正。

所有任务卡拆解完成后，回到任务看板，就能看到刚刚创建的卡片。选中任意卡片按 `Enter` 可查看完整内容，按 `Esc` 关闭查看窗口。

![任务卡创建完成，卡片 1 已进入进行中](images/getting-started/08-board-running.png)

> 注：早期 beta 截图中出现的任务组卡片和 `3:or-...` 编排窗口已在 Kander 2.0 退役；现在看板只展示独立任务卡，并通过自动接力调度后续卡片。

看板分为五列：“待办池（Backlog）”、“待处理（Todo）”、“进行中（Working）”、“审核中（Review）”、“已完成（Done）”。

新建的卡片在获得授权前会停留在“待办池”；仅创建卡片不会自动拉起执行 Agent。

---

## 看卡片跑起来

如果之前选了 1 或 2，任务会按照依赖次序自动推进。如果选了 3（只建卡不启动），可以选中卡片 1（项目脚手架与 lint），按 `m` 键选择启动任务。

卡片 1 启动后，背后会发生这三件事：

1. 卡片 1 从“待办池”进入“待处理”，随后被认领并启动，移入“进行中”。
2. Kander 为卡片 1 分配一条独立的任务分支和一个隔离的 Git Worktree，再通过 `tmux` 在新窗口里拉起执行 Agent。
3. 执行 Agent 读入任务卡契约，初始化 `pyproject.toml`、配置好 `ruff` 和 `pytest`、搭建最简目录结构，跑通 `ruff check .` 和 `pytest` 后提交代码。

在看板界面里，你不需要一直盯着日志刷屏，几个快捷键就能掌握全局：

| 按键    | 作用                                         |
| ------- | -------------------------------------------- |
| `Enter` | 查看选中卡片的完整内容、验收清单与执行记录   |
| `m`     | 打开卡片操作菜单（启动、移动状态、归档等）   |
| `y`     | 复制选中卡片的任务 ID                        |
| `/`     | 搜索或过滤卡片                               |
| `c`     | 拉起一个独立的对话会话（随时讨论，不占卡片） |
| `r`     | 手动刷新看板状态                             |

在项目目录里运行 `kander list working` 和 `kander list review`，可以分别查看进行中和审核中的卡片。想看整个项目，运行 `kander list --json`；如果想在浏览器里查看看板，也可以运行 `kander web` 启动本地 Web 界面。需要做脚本集成或事件自动化时，所有输入型子命令支持 `--schema` 自描述与 `-` 从标准输入读取，还可以配合 `kander event list/tail`、`kander hook`（Webhook / Exec 事件钩子）与 `kander server export` 使用。按 `state` 分组能看出卡片在哪一列，按 `result` 统计 `completed` 能算出累计完成量。

以 2026 年 12 月 26 日的 QuickTUI 看板为例，3,342 张卡中有 3,235 张已完成，另有 77 张归档、12 张废弃。还需要跟进的是剩下的 **18 张**，其中 7 张进行中、1 张审核中。要看最近一周交付了多少张，再按 `finished_at` 筛选已完成卡。12 月 20 日到 26 日，这个看板完成了 **237 张**。[查看 17 个项目的统计明细](production-stats-cn.md)

如果你好奇各个 Agent 正在干嘛，在 `tmux` 里按 `Ctrl+b` 再按 `w`，就能打开窗口列表，直接预览和切换所有运行中的窗口：
![在 tmux 中按 Ctrl+b w 查看窗口列表](images/getting-started/09-tmux-windows.png)

> 注：截图来自早期 beta，其中高亮的 `3:or-...` 编排窗口已在 Kander 2.0 退役；Kander 2.0 不会开启编排窗口，只保留看板、对话和任务执行窗口。

可以看到，Kander 为每类角色自动命名并分配了独立窗口，互不干扰：

- `1:kander`：终端看板主界面。
- `2:chat-...`：刚才讨论规划的对话会话。
- `3:kb-...`：正在执行具体任务卡的 Agent 窗口，窗口名直接对应卡片标题。

上下移动光标，就能在下方预览窗口的实时输出。按 `Enter` 可以切进去旁观或手动介入。看完再按 `Ctrl+b` + `w`（或 `Ctrl+b` + `1`）就能切回看板。

卡片 1 交付后，Kander 会在同一份授权下自动启动卡片 2。

---

## 审核循环

对于绑定仓库的任务，执行 Agent 会在“进行中（Working）”状态下完成审核闭环；“审核中（Review）”列承载的是已发布待集成的交付物。

很多时候，执行 Agent 自己写代码、自己写测试、自己说“全绿了”，其实暗藏隐患。比如测试只测了 happy path，或者为了过测试顺手把断言写弱了。

Kander 的做法是**把执行和审核物理隔离：**

1. 启动独立审核 Agent
    - Kander 在隔离的审核运行环境里拉起另一个 Agent（推荐是与执行者不同厂商的模型），把任务卡的验收清单和这次提交的代码 diff 交给它。
2. 分角色审核
    - PMQA：站在产品与质量视角，逐条核对验收清单，专门抓功能遗漏、边界缺陷、架构违规以及“假绿测试”。架构违规比如卡片 2 里不小心在 `web/logic.js` 里碰了 `document`，或者把业务判断写进了 `web/ui.js`。
    - Security：站在安全视角，检查输入校验、文件路径安全、SQL 注入、错误处理泄漏等问题。卡片 3 读写纯文本文件时的路径与并发安全，卡片 4 的 `sqlite3` 语句是否全部参数化，都是这一关重点检查的地方。
3. 结构化处置，不盲从
    - 审核 Agent 发现的问题会按阻塞项和非阻塞项记录下来。
    - **执行 Agent 不能照单全收，也不能随便无视，必须逐条核实。**
        - 确认为真问题 → 修复代码、补齐测试，然后触发增量复审，直到审核 Agent 确认闭环。
        - 审核 Agent 误报 → 执行 Agent 必须贴出具体的代码位置和逻辑证据，正式驳回。
        - 确实存在但不属于本卡范围的小改进 → 可以标记为推迟，由 Kander 记入项目的残余账本，不阻塞当前交付，也不会悄悄丢掉。

只有当所有阻塞项都完成处置并通过复审，卡片才会拿到放行资格。在选项面板的“流程图”里可以直观看到这套审核与增量复审循环：

![Kander 选项面板中的执行与两阶段审核流程图](images/getting-started/10-workflow-chart.png)

---

## 并行运行卡片

等卡片 2 通过审核并合并后，整个流程最爽的时刻就到了。

回头看一开始的依赖表：

```text
卡片 1（脚手架 + ruff/pytest）
  └── 卡片 2（三层分离的基础 Web 界面）
        ├── 卡片 3（Python 后端 + 纯文本存储） ──▶ 卡片 4（迁移到 SQLite）
        └── 卡片 5（现代风格主题）
```

卡片 2 一合并，看板上同时有两条路可以走：

- 存储路线按顺序串行：卡片 3 实现文本存储与 HTTP API，卡片 4 将存储迁移到 SQLite，两者都修改数据层。
- 表现层路线：卡片 5 换上现代风格主题，只改 `web/styles.css` 和表现层模板，不动逻辑层和数据层接口。只要卡片 2 完成，它就可以立刻启动，和卡片 3、卡片 4 并行运行。

各自独立交付的卡片使用独立工作树；对于高度复杂、需要共享同一工作树接力推进的实现，可使用[线性交接](handoff-contract.md)（同一时间仅一个写入者），由末卡在合回前完成整链的累计验证与审核。

在普通的多窗口 AI 开发里，同时跑两张卡最怕三件事：文件写冲突、分支切乱、谁改了什么说不清。Kander 用三层机制兜底：

1. 冲突感知调度：启动并行任务前，Kander 会结合任务范围与在途分支做重叠检查。一旦发现两张卡会触碰相同的模块或热点文件（比如 `pyproject.toml` 或同一个接口文件），就强制串行。
2. Worktree + 终端隔离：卡片 3 和卡片 5 各自拥有独立的目录、独立的任务分支和独立的终端会话。卡片 3 在跑 `pytest` 验证文件读写接口的同时，卡片 5 在调 CSS 主题变量和响应式布局，两边互不干扰。
3. 服务端统一管理：Kander 2.0 的 `kander server` 统一管理卡片状态、认领租约和并发写操作。你可以把卡片 3 放在台式机跑、卡片 5 放在笔记本跑。只要连着同一个 server，两台机器看到的就是同一个看板，一张卡同一时间只会被一处认领。

这时再打开 `kander` 看板，你会看到“进行中”列同时亮着两张卡。也可能卡片 5 已经进了“审核中”，卡片 3 还在补边界测试。或者卡片 3 刚合完，卡片 4 已经自动接上。你只需要在看板上看进度，偶尔处理需要人类拍板的决策。

---

## 交付

当一张卡通过全部审核并完成最终验证后，Kander 会按依赖顺序推进集成与交付：

1. 合回主干：把任务分支合入项目的集成分支（本文为 `main`），在目标分支上再次运行 `ruff check .` 和 `pytest` 做最终验证。
2. 卡片完结：卡片移入“已完成”，Kander 自动清理该卡在远程仓库产生的审核证据引用。
3. Worktree 回收：`kander gc` 回收已完结卡片遗留的本地 Worktree、任务分支和执行记录。它默认只回收完结超过 7 天的卡片。任务全部跑完后想马上回收，先运行 `kander gc --dry-run --older-than 1h` 预览，确认无误后再运行 `kander gc --older-than 1h`。

阅读执行 Agent 的完成报告并核对已合入的目标分支。若使用了共享工作树接力，可运行 `kander start report <task-id>` 查看最终报告、前置清理与恢复状态。

本地启动服务，在浏览器打开 `http://127.0.0.1:8000`，就能看到最终交付的现代风格 Todo 应用，支持添加、筛选、编辑、删除与 SQLite 持久化：

![浏览器中运行最终交付的 Todo 应用](images/getting-started/14-todo-app-result.png)

后续追加的工作应单独授权。在遣散已完成的执行 Agent 前，先确认其所属主机与终态状态。

走完这 5 张卡，你拿到的不只是一个能用的 SQLite 版 Todo 应用，还包括：

- `git log --graph` 清晰呈现了目标分支中的独立提交与集成记录。

![git log --graph 展示并行分支、独立审核修复与干净合入主干的完整提交历史](images/getting-started/16-git-log.png)

- 完整的验收与审核记录：每张卡跑了什么命令、审核拦下了什么问题、怎么修的，全部留在看板记录里，可以追溯。
- 稳定的工程基线：项目已经有 `ruff`、`pytest`、三层架构和独立审核。后续继续加功能（比如标签筛选、截止日期、键盘快捷键），只需要接着往看板里添卡片。

---

## Kander 适合什么场景，不适合什么场景

Kander 用流程、隔离和独立审核，换取可预期的自动化交付质量。所以它有适合的场景，也有不划算的场景。

### 适合的场景

- 多步骤、有明确模块边界的功能开发与重构：像本文这样需要拆成 3 张以上任务卡持续推进的工作，卡片越多，规则和并行带来的收益越大。
- 想多 Agent 并行提速，又怕代码互相踩脚的项目：Worktree 隔离加上重叠检查，可以放心同时开多条线推进。
- 对质量有要求、不想被“假绿测试”坑到的生产仓库：独立的跨模型审核，能在合并之前拦下大量边界 bug、逻辑遗漏和偷懒测试。
- 想平衡模型成本与质量的团队或独立开发者：强模型定计划、做关键审核，快的、便宜的模型跑小卡。
- 多机协作或长周期项目：Kander 2.0 的服务端模式让多台开发机共享同一个看板。配合 `kander` TUI 和残余账本，跨天、跨周推进任务也不会丢上下文。

### 不适合的场景

- 两分钟就能改完的一行小改动：改个文案、修个拼写错误、调个颜色值，走完“建卡 → Worktree → 独立审核 → 合并”太重了。遇到这种事，直接在任务执行选项里选 4（跳过看板直接改）就行。
- 方向还没想清楚的探索性原型：如果你自己都不知道要做什么，只想随便写点代码试手感，先用普通对话（或在看板里按 `c` 开个对话会话）把想法聊透，再决定要不要立卡。
- 完全没有任何校验手段、也不打算写验收标准的项目：Kander 的门禁依赖可验证的契约。如果既没有构建、lint、测试，也不写清楚“怎样算完成”，审核 Agent 只能凭感觉评价，规则的作用会大打折扣。

---

回到文章开头的问题：项目一变大，AI 就容易改乱。准备好了，就从这个 5 张卡的 Todo 项目开始：先装好 Kander 2.0，用你手头最强的模型把计划写扎实，然后打开 `kander`，看着它们一张一张跑进“已完成”。
