# Kander 2.0 更新内容

[English](whats-new-2.0.md) | **简体中文** | [繁體中文](whats-new-2.0-tw.md) | [日本語](whats-new-2.0-ja.md) | [한국어](whats-new-2.0-ko.md)

Kander 2.0 将看板数据从仓库内的 `kanban/` 目录迁移到常驻后台服务，并围绕多项目、多主机和连续任务补齐了调度与界面能力。

## 主要新功能

### 任务自动接力

在任务卡中声明前置依赖（`PREREQUISITES`）或线性共享工作树接力（`HANDOFF_TO`）并完成一次授权后，`kander server` 与 `kander worker` 会按顺序自动启动后续任务，不再需要额外的编排 Agent 持续跟进。参见 [Linear worktree handoff contract](handoff-contract.md) 与 [Scheduled execution and reports](handoff-contract.md#scheduled-execution-and-reports)。

### 跨项目总览

在终端看板按 `p` 可查看同一服务端下所有项目处于 `working` 和 `review` 状态的任务卡，选中后按 `Enter` 直接切换过去。Web 界面中也提供对应的 `Projects` 与 `In flight` 视图。参见 [Local Web UI](web-ui.md) 与 [Distributed server](distributed-server.md)。

### 本地 Web 看板

运行 `kander web` 即可在浏览器中打开与终端看板功能一致的界面，包含实时状态同步、任务详情、启动与操作表单、配置项、流程图、GitHub Issues 以及跨项目总览。参见 [Local Web UI](web-ui.md)。

### 多机执行

一台 `kander server` 可以接入多台机器上的 `kander worker`。使用 `kander host list` 查看在线主机，启动任务时通过 `kander start --host <主机名> <task-id>` 指定运行主机。参见 [Distributed server](distributed-server.md)。

### 模型路由与审查模式

执行阶段细分为 `routine`、`standard`、`hard`、`frontier` 四档，可分别指定 Agent、模型和推理强度。审查阶段支持 `auto`、`required`、`skip` 和 `self`（由执行 Agent 自审），也可开启 `combined` 模式合并审查角色，减少不必要的 token 消耗。参见 [多模型路由](multi-model-routing-cn.md) 与 [Workflow chart](workflow-chart.md)。

### 事件流与钩子（`kander hook`）

2.0 将看板上的状态流转、认领、审查和启动指令记录为持久化事件流。你可以用 `kander event list` / `kander event tail` 查询或实时跟踪事件，也可以通过 `kander hook` 配置 Webhook（推送到外部服务、群机器人或 CI）或 Exec CLI 钩子（在 `kander server` / `kander worker` 主机上执行本地脚本）。参见 [Event hooks](event-hooks.md)。

## 相比 1.x 的主要变化

- 看板数据改为保存在后台服务中。原有的 `kanban/` 目录会保留在仓库里作为备份，但不再更新；可以通过终端看板的导入提示或 `kander migrate` 将旧看板导入到 2.0 服务端。
- Kander 不再修改 Agent 的全局配置目录。规则改为写入每个项目的 `AGENTS.md` 等文件，需要提交到仓库。
- 任务组和 `orchestrate` 已停用，多任务串联改用 `PREREQUISITES` 与 `HANDOFF_TO` 自动接力。

详细迁移步骤见 [从 Kander 1.x 升级到 2.0](upgrade-v1-to-v2-cn.md) 与 [Retiring task groups and orchestration](group-retirement.md)。

## 终端内的更新弹窗

从 `2.0.0` 正式版之前的版本（包括 1.x、`beta` 与 `rc`）升级后，打开终端看板会自动弹出 2.0 更新内容浮层；全新安装或从 `2.0.0` 及更新版本升级不会自动弹出。按 `Enter` 或 `Esc` 仅关闭本次弹窗，按 `x` 后后续升级也不再自动提示，在看板界面随时按 `w` 可重新查看。
