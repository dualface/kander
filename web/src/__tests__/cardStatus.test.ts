import { describe, expect, it } from "vitest";
import webCn from "../../../internal/i18n/locales/web/zh-CN.json";
import webEn from "../../../internal/i18n/locales/web/en.json";
import { cardsByState, defaultNarrowColumn, displayedColumnStates, resolveColumnWindow, stepNarrowColumn } from "../components/boardModel";
import { cardExecutor, cardStatus, formatCardStatus } from "../components/cardStatus";
import { format, formatDuration, formatRelativeTime } from "../format";
import { makeBoard, makeCard } from "../test/fixtures";

const NOW = new Date("2026-12-22T12:00:00Z");

function makeT(catalog: Record<string, string>) {
  return (key: string, ...args: (string | number)[]) => format(catalog[key] ?? key, args);
}

const tCn = makeT(webCn as Record<string, string>);
const tEn = makeT(webEn as Record<string, string>);

describe("cardStatus rules (Spec Section 6)", () => {
  it("evaluates rules 1-7 in strict priority order for working and review cards", () => {
    const r1 = cardStatus(
      makeCard({
        task_id: "t1",
        title: "T1",
        state: "working",
        claim: { status: "lost", client_id: "c1", host: "h1", owner: "claude", generation: 1 },
        agent_status: { class: "working", status: "alive", runtime_state: "working", reason: "", valid: true },
      }),
      NOW,
      "cn",
    );
    expect(r1).toMatchObject({ tone: "attention", needsAttention: true });
    expect(formatCardStatus(r1!, tCn)).toBe("执行已中断 · 认领已丢失");

    const r2 = cardStatus(
      makeCard({
        task_id: "t2",
        title: "T2",
        state: "review",
        claim: { status: "lapsed", client_id: "c1", host: "h1", owner: "codex", generation: 1 },
        agent_status: { class: "lost", status: "stopped", runtime_state: "", reason: "", valid: true },
      }),
      NOW,
      "cn",
    );
    expect(r2).toMatchObject({ tone: "attention", needsAttention: true });
    expect(formatCardStatus(r2!, tCn)).toBe("执行已中断 · 认领已过期");

    const r3 = cardStatus(
      makeCard({
        task_id: "t3",
        title: "T3",
        state: "working",
        claim: { status: "active", client_id: "c1", host: "h1", owner: "claude", generation: 1 },
        agent_status: { class: "blocked", status: "alive", runtime_state: "blocked", reason: "", valid: true },
      }),
      NOW,
      "cn",
    );
    expect(r3).toMatchObject({ tone: "attention", needsAttention: true });
    expect(formatCardStatus(r3!, tCn)).toBe("等待你的回复");

    const r4 = cardStatus(
      makeCard({
        task_id: "t4",
        title: "T4",
        state: "working",
        agent_status: { class: "waiting", status: "alive", runtime_state: "idle", reason: "", valid: true },
      }),
      NOW,
      "cn",
    );
    expect(r4).toMatchObject({ tone: "attention", needsAttention: true });
    expect(formatCardStatus(r4!, tCn)).toBe("已停下，等待输入");

    const r5 = cardStatus(
      makeCard({
        task_id: "t5",
        title: "T5",
        state: "review",
        agent_status: { class: "lost", status: "stopped", runtime_state: "", reason: "", valid: true },
      }),
      NOW,
      "cn",
    );
    expect(r5).toMatchObject({ tone: "attention", needsAttention: true });
    expect(formatCardStatus(r5!, tCn)).toBe("Agent 已退出");

    const r6Working = cardStatus(
      makeCard({
        task_id: "t6w",
        title: "T6W",
        state: "working",
        started_at: "2026-12-22T11:17:00Z",
        agent_status: { class: "working", status: "alive", runtime_state: "working", reason: "", valid: true },
      }),
      NOW,
      "cn",
    );
    expect(r6Working).toMatchObject({ tone: "running", icon: "spinner", needsAttention: false });
    expect(formatCardStatus(r6Working!, tCn)).toMatch(/^正在执行 · 43/);

    const r6WorkingNoStart = cardStatus(
      makeCard({
        task_id: "t6w2",
        title: "T6W2",
        state: "working",
        agent_status: { class: "working", status: "alive", runtime_state: "working", reason: "", valid: true },
      }),
      NOW,
      "cn",
    );
    expect(formatCardStatus(r6WorkingNoStart!, tCn)).toBe("正在执行");

    const r6Review = cardStatus(
      makeCard({
        task_id: "t6r",
        title: "T6R",
        state: "review",
        started_at: "2026-12-22T11:17:00Z",
        agent_status: { class: "working", status: "alive", runtime_state: "working", reason: "", valid: true },
      }),
      NOW,
      "cn",
    );
    expect(r6Review).toMatchObject({ tone: "running", icon: "spinner", needsAttention: false });
    expect(formatCardStatus(r6Review!, tCn)).toBe("正在审核");

    for (const agentClass of [undefined, "unreported", "unknown"]) {
      const r7 = cardStatus(
        makeCard({
          task_id: `t7-${agentClass ?? "none"}`,
          title: "T7",
          state: "working",
          agent_status: agentClass ? { class: agentClass, status: "alive", runtime_state: agentClass, reason: "", valid: true } : undefined,
        }),
        NOW,
        "cn",
      );
      expect(r7).toMatchObject({ tone: "muted", needsAttention: false });
      expect(formatCardStatus(r7!, tCn)).toBe("执行中 · 暂无 Agent 状态");
    }
  });

  it("evaluates rules 8-13 and returns null for idle backlog/todo/completed/archived/trash cards", () => {
    const r8Empty = cardStatus(
      makeCard({
        task_id: "t8",
        title: "T8",
        state: "todo",
        flow: { role: "standalone", status: "active", start: { state: "waiting", attempt: 1 }, action: "" },
      }),
      NOW,
      "cn",
    );
    expect(r8Empty).toMatchObject({ tone: "muted", needsAttention: false });
    expect(formatCardStatus(r8Empty!, tCn)).toBe("排队中");

    for (const state of ["ready", "starting"] as const) {
      const r9 = cardStatus(
        makeCard({
          task_id: `t9-${state}`,
          title: "T9",
          state: "backlog",
          flow: { role: "standalone", status: "active", start: { state, attempt: 1 }, action: "" },
        }),
        NOW,
        "cn",
      );
      expect(r9).toMatchObject({ tone: "muted", needsAttention: false });
      expect(formatCardStatus(r9!, tCn)).toBe("正在启动");
    }

    const r10 = cardStatus(
      makeCard({
        task_id: "t10",
        title: "T10",
        state: "todo",
        flow: { role: "standalone", status: "active", start: { state: "retry", attempt: 2 }, action: "" },
      }),
      NOW,
      "cn",
    );
    expect(r10).toMatchObject({ tone: "muted", needsAttention: false });
    expect(formatCardStatus(r10!, tCn)).toBe("启动失败，稍后自动重试");

    const r11Empty = cardStatus(
      makeCard({
        task_id: "t11",
        title: "T11",
        state: "todo",
        flow: { role: "standalone", status: "active", start: { state: "blocked", attempt: 1 }, action: "" },
      }),
      NOW,
      "cn",
    );
    expect(r11Empty).toMatchObject({ tone: "attention", needsAttention: true });
    expect(formatCardStatus(r11Empty!, tCn)).toBe("无法自动启动");

    const r12 = cardStatus(makeCard({ task_id: "t12", title: "T12", state: "handed_off" }), NOW, "cn");
    expect(r12).toMatchObject({ tone: "muted", needsAttention: false });
    expect(formatCardStatus(r12!, tCn)).toBe("已移交，等待后续任务完成");

    const r13 = cardStatus(makeCard({ task_id: "t13", title: "T13", state: "done", result: "cancelled" }), NOW, "cn");
    expect(r13).toMatchObject({ tone: "muted", needsAttention: false });
    expect(formatCardStatus(r13!, tCn)).toBe("已取消");

    const r13Unknown = cardStatus(makeCard({ task_id: "t13u", title: "T13U", state: "done", result: "custom_res" }), NOW, "cn");
    expect(formatCardStatus(r13Unknown!, tCn)).toBe("结果（custom_res）");

    expect(
      cardStatus(
        makeCard({
          task_id: "done-ok",
          title: "Done",
          state: "done",
          result: "completed",
          claim: { status: "released", client_id: "c1", host: "h1", owner: "claude", generation: 1 },
        }),
        NOW,
        "cn",
      ),
    ).toBeNull();
    expect(cardStatus(makeCard({ task_id: "b1", title: "B1", state: "backlog" }), NOW, "cn")).toBeNull();
    expect(cardStatus(makeCard({ task_id: "a1", title: "A1", state: "archived" }), NOW, "cn")).toBeNull();
    expect(cardStatus(makeCard({ task_id: "tr1", title: "TR1", state: "trash" }), NOW, "cn")).toBeNull();
  });

  it("maps every waiting reason code and formats unlisted waiting reasons in parentheses", () => {
    const cases: Array<[string, string]> = [
      ["awaiting_completion", "排队中 · 等待前置任务"],
      ["awaiting_handoff", "排队中 · 等待上一张卡移交"],
      ["dependency_unavailable", "排队中 · 暂时读不到任务"],
      ["completion_unknown", "排队中 · 暂时读不到任务"],
      ["member_unavailable", "排队中 · 暂时读不到任务"],
      ["task_unavailable", "排队中 · 暂时读不到任务"],
      ["host_unknown", "排队中 · 执行主机不在线"],
      ["host_offline", "排队中 · 执行主机不在线"],
      ["host_unsupported", "排队中 · 执行主机版本不支持"],
      ["host_project_missing", "排队中 · 执行主机没有登记本项目"],
      ["host_agent_unavailable", "排队中 · 执行主机没有所需 Agent"],
      ["host_launcher_unavailable", "排队中 · 执行主机没有可用启动器"],
      ["host_name_conflict", "排队中 · 执行主机名称冲突"],
      ["client_id_conflict", "排队中 · 执行主机标识冲突"],
    ];

    for (const [reason, expected] of cases) {
      const info = cardStatus(
        makeCard({
          task_id: `w-${reason}`,
          title: "Queued",
          state: "todo",
          flow: { role: "standalone", status: "active", start: { state: "waiting", attempt: 1, reason }, action: "" },
        }),
        NOW,
        "cn",
      );
      expect(info, reason).toMatchObject({ tone: "muted", needsAttention: false });
      expect(info?.reasonKey, reason).toBeDefined();
      expect(formatCardStatus(info!, tCn), reason).toBe(expected);
      expect(formatCardStatus(info!, tEn), reason).not.toContain(`(${reason})`);
    }

    const unlisted = cardStatus(
      makeCard({
        task_id: "w-unlisted",
        title: "Queued unlisted",
        state: "todo",
        flow: { role: "standalone", status: "active", start: { state: "waiting", attempt: 1, reason: "future_wait_code" }, action: "" },
      }),
      NOW,
      "cn",
    );
    expect(formatCardStatus(unlisted!, tCn)).toBe("排队中（future_wait_code）");
    expect(formatCardStatus(unlisted!, tEn)).toBe("Queued (future_wait_code)");
  });

  it("maps every blocked reason code and formats unlisted blocked reasons in parentheses", () => {
    const cases: Array<[string, string]> = [
      ["contract_drift", "无法自动启动 · 任务卡在授权后有改动"],
      ["authorization_revoked", "无法自动启动 · 启动授权已撤销"],
      ["policy_revision_stale", "无法自动启动 · 项目策略在授权后有改动"],
      ["repository_changed", "无法自动启动 · 项目的仓库绑定在授权后有改动"],
      ["task_backlog", "无法自动启动 · 任务卡已离开待办"],
      ["task_working", "无法自动启动 · 任务卡已离开待办"],
      ["task_handed_off", "无法自动启动 · 任务卡已离开待办"],
      ["task_review", "无法自动启动 · 任务卡已离开待办"],
      ["task_done", "无法自动启动 · 任务卡已离开待办"],
      ["task_archived", "无法自动启动 · 任务卡已离开待办"],
      ["task_trash", "无法自动启动 · 任务卡已离开待办"],
      ["handoff_invalid", "无法自动启动 · 移交链无效"],
      ["held_by_other", "无法自动启动 · 工作区由其他主机占用"],
      ["dependency_archived", "无法自动启动 · 前置任务没有完成"],
      ["dependency_trash", "无法自动启动 · 前置任务没有完成"],
      ["dependency_handed_off", "无法自动启动 · 前置任务没有完成"],
      ["dependency_evidence_unknown", "无法自动启动 · 缺少前置任务的合并证据"],
      ["handoff_conflict", "无法自动启动 · 移交记录不一致"],
      ["intent_mismatch", "无法自动启动 · 移交记录不一致"],
      ["intent_order_mismatch", "无法自动启动 · 移交记录不一致"],
      ["intent_not_pending", "无法自动启动 · 移交记录不一致"],
      ["already_claimed", "无法自动启动 · 任务卡已被认领"],
      ["host_lost", "无法自动启动 · 执行主机已失联"],
      ["superseded", "无法自动启动 · 启动指令已被替代"],
      ["launch_rolled_back", "无法自动启动 · 启动失败并已回滚"],
      ["expired", "无法自动启动 · 启动指令已超时"],
      ["cancelled", "无法自动启动 · 启动指令已取消"],
      ["order_ended", "无法自动启动 · 启动指令已结束"],
    ];

    for (const [reason, expected] of cases) {
      const info = cardStatus(
        makeCard({
          task_id: `b-${reason}`,
          title: "Blocked",
          state: "todo",
          flow: { role: "standalone", status: "active", start: { state: "blocked", attempt: 1, reason }, action: "" },
        }),
        NOW,
        "cn",
      );
      expect(info, reason).toMatchObject({ tone: "attention", needsAttention: true });
      expect(info?.reasonKey, reason).toBeDefined();
      expect(formatCardStatus(info!, tCn), reason).toBe(expected);
      expect(formatCardStatus(info!, tEn), reason).not.toContain(`(${reason})`);
    }

    const unlisted = cardStatus(
      makeCard({
        task_id: "b-unlisted",
        title: "Blocked unlisted",
        state: "todo",
        flow: { role: "standalone", status: "active", start: { state: "blocked", attempt: 1, reason: "future_block_code" }, action: "" },
      }),
      NOW,
      "cn",
    );
    expect(unlisted).toMatchObject({ tone: "attention", needsAttention: true });
    expect(formatCardStatus(unlisted!, tCn)).toBe("无法自动启动（future_block_code）");
    expect(formatCardStatus(unlisted!, tEn)).toBe("Cannot auto-start (future_block_code)");
  });

  it("extracts executor only for active non-terminal cards and omits done claims", () => {
    expect(
      cardExecutor(
        makeCard({
          task_id: "d1",
          title: "Done",
          state: "done",
          owner: "claude",
          claim: { status: "released", client_id: "c1", host: "center5900", owner: "claude", generation: 1 },
        }),
      ),
    ).toBeNull();
    expect(
      cardExecutor(
        makeCard({
          task_id: "w1",
          title: "Working",
          state: "working",
          claim: { status: "active", client_id: "c1", host: "center5900", owner: "claude", generation: 1 },
        }),
      ),
    ).toEqual({ agent: "claude", host: "center5900" });
    expect(cardExecutor(makeCard({ task_id: "t1", title: "Todo", state: "todo" }))).toBeNull();
  });
});

describe("boardModel narrow column defaults and paging", () => {
  it("picks the first non-empty column in working > review > todo > backlog > done order", () => {
    const baseCols = ["backlog", "todo", "working", "review", "done"];
    const withWorking = cardsByState([makeCard({ task_id: "1", title: "a", state: "done" }), makeCard({ task_id: "2", title: "b", state: "working" })]);
    expect(defaultNarrowColumn(baseCols, withWorking)).toBe("working");

    const withReview = cardsByState([makeCard({ task_id: "1", title: "a", state: "todo" }), makeCard({ task_id: "2", title: "b", state: "review" })]);
    expect(defaultNarrowColumn(baseCols, withReview)).toBe("review");

    const withTodo = cardsByState([makeCard({ task_id: "1", title: "a", state: "backlog" }), makeCard({ task_id: "2", title: "b", state: "todo" })]);
    expect(defaultNarrowColumn(baseCols, withTodo)).toBe("todo");

    const withBacklog = cardsByState([makeCard({ task_id: "1", title: "a", state: "done" }), makeCard({ task_id: "2", title: "b", state: "backlog" })]);
    expect(defaultNarrowColumn(baseCols, withBacklog)).toBe("backlog");

    const withDone = cardsByState([makeCard({ task_id: "1", title: "a", state: "done" })]);
    expect(defaultNarrowColumn(baseCols, withDone)).toBe("done");

    expect(defaultNarrowColumn(baseCols, new Map())).toBe("backlog");
  });

  it("steps narrow columns left and right clamped at ends and expands page limit for selection", () => {
    const data = makeBoard([]);
    const cols = displayedColumnStates(data);
    expect(cols).toEqual(["backlog", "todo", "working", "review", "done"]);
    expect(stepNarrowColumn(cols, "backlog", "left")).toBe("backlog");
    expect(stepNarrowColumn(cols, "backlog", "right")).toBe("todo");
    expect(stepNarrowColumn(cols, "done", "right")).toBe("done");

    const cards = Array.from({ length: 120 }, (_, i) => makeCard({ task_id: `t-${i}`, title: `T${i}`, state: "done" }));
    expect(resolveColumnWindow(cards, undefined, "t-49", null)).toEqual({ start: 0, end: 50 });
    expect(resolveColumnWindow(cards, undefined, "t-50", null)).toEqual({ start: 0, end: 100 });
    expect(resolveColumnWindow(cards, undefined, null, "t-119")).toEqual({ start: 70, end: 120 });
    expect(resolveColumnWindow(cards, { start: 70, end: 120 }, "t-69", "t-119")).toEqual({ start: 20, end: 120 });
    expect(resolveColumnWindow(cards, { start: 70, end: 120 }, "t-0", null)).toEqual({ start: 0, end: 50 });
    expect(resolveColumnWindow(cards, { start: 50, end: 150 }, "t-74", null)).toEqual({ start: 50, end: 150 });
    expect(resolveColumnWindow(cards, { start: 0, end: 100 }, "t-74", null)).toEqual({ start: 0, end: 100 });
    expect(resolveColumnWindow(cards.slice(0, 10), { start: 70, end: 120 }, null, null)).toEqual({ start: 0, end: 120 });
    expect(resolveColumnWindow([], { start: 70, end: 120 }, null, null)).toEqual({ start: 0, end: 50 });
  });

  it("formats elapsed durations and relative times by language", () => {
    expect(formatDuration("2026-12-22T11:17:00Z", NOW, "en")).toMatch(/43/);
    expect(formatDuration("2026-12-22T09:30:00Z", NOW, "cn")).toMatch(/2.*30/);
    expect(formatDuration("invalid", NOW, "en")).toBe("");
    expect(formatRelativeTime("2026-12-20T12:00:00Z", NOW, "en")).toMatch(/2 days ago/);
    expect(formatRelativeTime("2026-12-20T12:00:00Z", NOW, "cn")).toMatch(/前天|2天前/);
    expect(formatRelativeTime("", NOW, "en")).toBe("");
  });
});
