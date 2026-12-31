# 如何高效推进任务: 使用 kander

作者: [dualface](https://github.com/dualface)

[English](how-to-advance-tasks-efficiently-en.md) | **简体中文** | [日本語](how-to-advance-tasks-efficiently-ja.md) | [한국어](how-to-advance-tasks-efficiently-ko.md)

## kander 是什么?

- 使用 Markdown 定义的任务卡系统.
- 使用规则驱动的任务编排系统.
- 加上一个容易使用的 TUI 界面.

## 如何安装

1. 安装 [Kander 2.0](https://github.com/dualface/kander/releases)（macOS 可用 `brew install dualface/tap/kander`，Windows 可用 `winget install --id 9PP6KKPM43KV -e --source msstore`），运行 `kander install` 配置服务端。
2. 在 Git 仓库里运行 `kander init --project my-project`，把 `my-project` 换成项目名。按提示提交规则入口文件。[入门指南](getting-started-cn.md)

## 任务卡从何而来?

1. 用户和 Agent 讨论需求, 或者要求 Agent 查看 GitHub issue.
2. 用户和 Agent 交流, 确定要完成的任务.
3. 用户要求 Agent 创建任务卡.

## 任务卡里有什么?

- 任务卡根据任务复杂度, 由一个或多个 Markdown 文件构成.
- 任务卡由 Kander 服务端统一保存。
- Markdown 包含完成任务需要的所有信息:
  - 任务描述
  - 任务清单
  - 验收清单

## 如何启动任务卡?

- Agent 通常会主动询问是否启动任务卡.
- 用户也可以明确告诉 Agent 启动任务卡.

## 任务卡如何执行?

- Agent 会根据规则, 使用 `kander start` 命令开启一个 Agent 来执行任务卡中描述的任务.
- 用户可以使用 `kander` 命令启动 TUI 界面（或运行 `kander web` 打开本地 Web 界面）, 查看所有任务的状态.

## TUI

![kander TUI 看板: Backlog / Todo / Working / Review / Done 五列](images/how-to-advance-tasks/board.png)

> 注：截图来自早期 TUI 界面；Kander 2.0 卡片不再显示 `Unassigned` 占位，快捷键改为 `m` 打开卡片操作菜单、`p` 查看跨项目进行中任务、`g` 查看 GitHub Issues。

## 用 Kander 2.0 查看项目进度

在已绑定的项目目录运行 `kander list working` 查看进行中的卡片，运行 `kander list review` 查看审核中的卡片。装有 `jq` 时，可用下面的命令统计每一列的卡数。

```sh
kander list --json | jq '.tasks | group_by(.state) | map({key: .[0].state, value: length}) | from_entries'
```

统计累计完成量时，数一数 `result` 为 `completed` 的卡。统计近期完成量时，再按当地时间筛选 `finished_at`。2026 年 12 月 26 日，QuickTUI 的 3,342 张卡里已有 3,235 张完成，其中近 7 天完成 237 张。[数据与口径](production-stats-cn.md)

## 调整执行任务的 Agent

- 按四个 `DIFFICULTY` 档位（`routine` / `standard` / `hard` / `frontier`）为任务指派不同的 Agent 和模型.
- 平衡质量和成本.

![任务执行与模型设置: 按 routine / standard / hard / frontier 四个 DIFFICULTY 档位指定 Agent、模型和推理档位](images/how-to-advance-tasks/execution-agents.png)

> 注：截图来自早期两档界面（含旧版内联可执行文件与进程名字段）；Kander 2.0 的「任务执行与模型」页按 `routine` / `standard` / `hard` / `frontier` 四个 `DIFFICULTY` 档位配置执行模型，外加对话 Agent 与启动器，可执行文件与进程定义已迁至 Schema v2 Agent JSON 文件。

## 调整审核 Agent

- 为不同的审核角色指派不同的 Agent 和模型.
- 交叉审核能够获得更好的效果.

![审核与模型设置: 按大/小卡配置 PMQA 与 Security 角色及 review_mode](images/how-to-advance-tasks/review-agents.png)

> 注：截图来自早期四角色（`PM` / `CSA` / `Hacker` / `QA`）及页内审核开关界面；Kander 2.0 已收拢为 `PMQA` 与 `Security` 两个角色，在「审核与模型」页按大/小卡配置审核员与 `review_mode`（`separate` / `combined`），而 `review_stages`（`auto` / `required` / `skip` / `self`）移至独立的「审核环节」页并由服务端项目策略同步。

## 完整工作流始终生效

- 完整工作流可以获得最高的质量回报.
- 所有规则对每个项目都生效.
- 选项面板的「流程设置」页只保留分支模式和 GitHub issue 完成后的处理.

## 开源, 可审计, 可定制

- 充分审计规则定义.
- 自定义规则具有更高的优先级.
- 在项目的 `AGENTS.md` 或 `CLAUDE.md` 里写自己的规则, 覆盖 kander 的规则.

## 感谢

<https://github.com/dualface/kander>

请大家 Star ;-)
