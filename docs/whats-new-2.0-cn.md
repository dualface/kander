# Kander 2.0 新特性

[English](whats-new-2.0.md) | 简体中文 | [日本語](whats-new-2.0-ja.md)

**Kander 2.0：任务自己往前走，一个看板管所有项目和电脑。**

从 `2.0.0` 正式版之前的任何版本（包括 1.x、`beta` 和 `rc` 预发布版）升级后，打开终端看板会自动显示应用内的新特性介绍浮层（全新安装或从 `2.0.0` 及更新的正式版升级不会自动显示）。按 `Enter` 或 `Esc` 仅本次关闭，按 `x` 后今后升级也不再自动出现；在终端看板界面随时按 `w` 可以重新打开。

## 新增功能

### 任务自动接力

一次交代好几个任务，Kander 按先后关系自动启动，不再需要一个 Agent 一直盯着。

- 通过 `PREREQUISITES`（前置依赖）或 `HANDOFF_TO`（线性共享工作树接力）串联任务，授权后由 `kander server` 与 `kander worker` 自动按顺序推进。
- 详细说明：[Linear worktree handoff contract](handoff-contract.md)、[Scheduled execution and reports](handoff-contract.md#scheduled-execution-and-reports)。

### 所有项目一眼看完

按 `p` 查看各项目正在做的任务，按回车切换过去。

- 在终端看板按 `p` 打开跨项目总览，或在 `kander web` 中查看 `Projects` / `In flight` 视图，统一查看服务端所有项目的进行中任务并快速切换。
- 详细说明：[Local Web UI](web-ui.md)、[Distributed server](distributed-server.md)。

### 在浏览器里用看板

运行 `kander web`。

- 在本地浏览器打开与终端看板功能一致的 Web 界面，支持 SSE 实时同步、任务详情、启动与操作表单、选项与流程图、GitHub Issues 以及跨项目总览。
- 详细说明：[Local Web UI](web-ui.md)。

### 多台电脑一起干活

共用一个看板，任务可以指定在哪台电脑上运行。

- 多台机器连接同一个 `kander server` 并运行 `kander worker`；可通过 `kander host list` 查看在线主机，使用 `kander start --host <主机名>` 将任务派发到指定电脑。
- 详细说明：[Distributed server](distributed-server.md)。

### 省 token

简单任务用便宜的模型，难的用强的；审查可以合并，也可以由执行的 Agent 自审。

- 按四档执行难度（`routine`、`standard`、`hard`、`frontier`）分别配置 Agent、模型与推理强度。
- 审查阶段支持 `auto`、`required`、`skip` 与 `self`（由执行 Agent 自审），并支持 `combined` 合并审查以减少轮次开销。
- 详细说明：[多模型路由](multi-model-routing-cn.md)、[Workflow chart](workflow-chart.md)。

## 事件通知（`kander hook`）

Kander 2.0 提供持久化、有序的看板事件流（任务状态变更、领取、审查、启动指令等），并可通过 `kander hook` 触发自动化通知与脚本：

- **Webhook 驱动**：向外部服务、群机器人或 CI 流水线推送事件通知。
- **Exec CLI 驱动**：在 `kander server` 或 `kander worker` 主机上执行本地命令或脚本。
- **事件查看与订阅**：使用 `kander event list` 与 `kander event tail` 查询或实时跟踪事件。
- 详细说明：[Event hooks](event-hooks.md)。

## 和 1.x 不同的地方

- **看板数据改由后台服务保存。** 旧的 `kanban/` 目录留着不动，但不再更新。可通过终端看板的一键导入框或 `kander migrate` 将旧看板导入到 2.0 服务端。
- **不再改动 Agent 的全局配置。** 规则写进每个项目的 `AGENTS.md` 等文件，需要提交到仓库。
- **任务组和 `orchestrate` 已停用**，由自动接力代替。
- 详细说明：[从 Kander 1.x 升级到 2.0](upgrade-v1-to-v2-cn.md)、[Retiring task groups and orchestration](group-retirement.md)。
