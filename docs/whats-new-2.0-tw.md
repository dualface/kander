# Kander 2.0 更新內容

[English](whats-new-2.0.md) | [简体中文](whats-new-2.0-cn.md) | **繁體中文** | [日本語](whats-new-2.0-ja.md) | [한국어](whats-new-2.0-ko.md)

Kander 2.0 將看板資料從儲存庫內的 `kanban/` 目錄移至常駐背景服務，並針對多專案、多主機與連續任務補齊了排程與介面功能。

## 主要新功能

### 任務自動接力

在任務卡中宣告前置依賴（`PREREQUISITES`）或線性共享工作樹接力（`HANDOFF_TO`）並完成一次授權後，`kander server` 與 `kander worker` 會依序自動啟動後續任務，不再需要額外的編排 Agent 持續跟進。參見 [Linear worktree handoff contract](handoff-contract.md) 與 [Scheduled execution and reports](handoff-contract.md#scheduled-execution-and-reports)。

### 跨專案總覽

在終端機看板按 `p` 可檢視同一伺服器下所有專案中處於 `working` 與 `review` 狀態的任務卡，選取後按 `Enter` 即可切換過去。Web 介面中也提供對應的 `Projects` 與 `In flight` 檢視。參見 [Local Web UI](web-ui.md) 與 [Distributed server](distributed-server.md)。

### 本機 Web 看板

執行 `kander web` 即可在瀏覽器中開啟與終端機看板功能一致的介面，包含即時狀態同步、任務詳情、啟動與操作表單、設定項、流程圖、GitHub Issues 以及跨專案總覽。參見 [Local Web UI](web-ui.md)。

### 多機執行

一台 `kander server` 可接入多台機器上的 `kander worker`。使用 `kander host list` 查看線上主機，啟動任務時透過 `kander start --host <主機名稱> <task-id>` 指定執行主機。參見 [Distributed server](distributed-server.md)。

### 模型路由與審查模式

執行階段細分為 `routine`、`standard`、`hard`、`frontier` 四檔，可分別指定 Agent、模型與推理強度。審查階段支援 `auto`、`required`、`skip` 與 `self`（由執行 Agent 自審），也可開啟 `combined` 模式合併審查角色，減少不必要的 token 消耗。參見 [多模型路由](multi-model-routing-cn.md) 與 [Workflow chart](workflow-chart.md)。

### 事件流與掛鉤（`kander hook`）

2.0 會將看板上的狀態流轉、認領、審查與啟動指令記錄為持久化事件流。你可以用 `kander event list` / `kander event tail` 查詢或即時追蹤事件，也能透過 `kander hook` 設定 Webhook（推送至外部服務、群組機器人或 CI）或 Exec CLI 掛鉤（在 `kander server` / `kander worker` 主機上執行本機腳本）。參見 [Event hooks](event-hooks.md)。

## 相比 1.x 的主要變更

- 看板資料改由背景服務保存。原有的 `kanban/` 目錄會保留在儲存庫中作為備份，但不再更新；可透過終端機看板的匯入提示或 `kander migrate` 將舊看板匯入 2.0 伺服器。
- Kander 不再修改 Agent 的全域設定目錄。規則改為寫入各專案的 `AGENTS.md` 等檔案，需要提交到儲存庫。
- 任務群組與 `orchestrate` 已停用，多任務串聯改用 `PREREQUISITES` 與 `HANDOFF_TO` 自動接力。

詳細遷移步驟見 [從 Kander 1.x 升級到 2.0](upgrade-v1-to-v2-cn.md) 與 [Retiring task groups and orchestration](group-retirement.md)。

## 終端機內的更新彈窗

從 `2.0.0` 正式版之前的版本（包含 1.x、`beta` 與 `rc`）升級後，開啟終端機看板會自動彈出 2.0 更新內容浮層；全新安裝或從 `2.0.0` 及更新版本升級不會自動彈出。按 `Enter` 或 `Esc` 僅關閉本次彈窗，按 `x` 後後續升級也不再自動提示，在看板介面隨時按 `w` 皆可重新檢視。
