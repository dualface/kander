# 历史派发记录

任务组与派发功能已从协议 17 起退役（当前版本使用协议 19），已完成的历史记录保留为只读证据。当前服务端会在启动时自动封存尚未封存的注册表，接受包含旧任务组与 `dispatches/` 记录的 v1 看板导入而不阻塞普通卡片，并支持通过 `kander update` 更新 `spec.md` 将未完成的旧任务组卡片转换为普通卡片（或将其移至 `archived` / `trash`）。详情以及在需要经过核验与声明的离线切换流程时，请参阅[任务组与编排退役指南](group-retirement.md)。

当前工作流请遵循[单卡审查与修复](review-disposition-cn.md)、[任务交付](distributed-integration.md)与[线性工作区交接](handoff-contract.md)。笔记与恢复均使用任务自身的执行身份，请参阅[启动与交付](launch-and-delivery.md#resume)。
