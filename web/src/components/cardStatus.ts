import { formatDuration } from "../format";
import type { Card } from "../types";
import type { IconName } from "../ui/Icon";

export type CardStatusTone = "attention" | "running" | "muted";

export interface CardStatusInfo {
  key: string;
  args: readonly (string | number)[];
  reasonKey?: string;
  tone: CardStatusTone;
  icon: IconName;
  needsAttention: boolean;
}

const WAITING_REASON_KEYS: Record<string, string> = {
  awaiting_completion: "web.wait_awaiting_completion",
  awaiting_handoff: "web.wait_awaiting_handoff",
  dependency_unavailable: "web.wait_task_unavailable",
  completion_unknown: "web.wait_task_unavailable",
  member_unavailable: "web.wait_task_unavailable",
  task_unavailable: "web.wait_task_unavailable",
  host_unknown: "web.wait_host_offline",
  host_offline: "web.wait_host_offline",
  host_unsupported: "web.wait_host_unsupported",
  host_project_missing: "web.wait_host_project_missing",
  host_agent_unavailable: "web.wait_host_agent_unavailable",
  host_launcher_unavailable: "web.wait_host_launcher_unavailable",
  host_name_conflict: "web.wait_host_name_conflict",
  client_id_conflict: "web.wait_client_id_conflict",
};

const BLOCKED_REASON_KEYS: Record<string, string> = {
  contract_drift: "web.block_contract_drift",
  authorization_revoked: "web.block_authorization_revoked",
  policy_revision_stale: "web.block_policy_revision_stale",
  repository_changed: "web.block_repository_changed",
  task_backlog: "web.block_task_left_todo",
  task_working: "web.block_task_left_todo",
  task_handed_off: "web.block_task_left_todo",
  task_review: "web.block_task_left_todo",
  task_done: "web.block_task_left_todo",
  task_archived: "web.block_task_left_todo",
  task_trash: "web.block_task_left_todo",
  handoff_invalid: "web.block_handoff_invalid",
  held_by_other: "web.block_held_by_other",
  dependency_archived: "web.block_dependency_incomplete",
  dependency_trash: "web.block_dependency_incomplete",
  dependency_handed_off: "web.block_dependency_incomplete",
  dependency_evidence_unknown: "web.block_dependency_evidence_unknown",
  handoff_conflict: "web.block_handoff_mismatch",
  intent_mismatch: "web.block_handoff_mismatch",
  intent_order_mismatch: "web.block_handoff_mismatch",
  intent_not_pending: "web.block_handoff_mismatch",
  already_claimed: "web.block_already_claimed",
  host_lost: "web.block_host_lost",
  superseded: "web.block_superseded",
  launch_rolled_back: "web.block_launch_rolled_back",
  expired: "web.block_order_expired",
  cancelled: "web.block_order_cancelled",
  order_ended: "web.block_order_ended",
};

const RESULT_KEYS: Record<string, string> = {
  cancelled: "web.result_cancelled",
  duplicate: "web.result_duplicate",
  wontfix: "web.result_wontfix",
  trashed: "web.result_trashed",
};

export function cardStatus(card: Card, now: Date, language: string): CardStatusInfo | null {
  if (card.state === "working" || card.state === "review") {
    const claimStatus = card.claim?.status;
    if (claimStatus === "lost") {
      return {
        key: "web.status_claim_lost",
        args: [],
        tone: "attention",
        icon: "error",
        needsAttention: true,
      };
    }
    if (claimStatus === "lapsed") {
      return {
        key: "web.status_claim_lapsed",
        args: [],
        tone: "attention",
        icon: "warning",
        needsAttention: true,
      };
    }

    const agentClass = card.agent_status?.class;
    if (agentClass === "blocked") {
      return {
        key: "web.status_agent_blocked",
        args: [],
        tone: "attention",
        icon: "question",
        needsAttention: true,
      };
    }
    if (agentClass === "waiting") {
      return {
        key: "web.status_agent_waiting",
        args: [],
        tone: "attention",
        icon: "clock",
        needsAttention: true,
      };
    }
    if (agentClass === "lost") {
      return {
        key: "web.status_agent_lost",
        args: [],
        tone: "attention",
        icon: "error",
        needsAttention: true,
      };
    }
    if (agentClass === "working") {
      if (card.state === "review") {
        return {
          key: "web.status_reviewing",
          args: [],
          tone: "running",
          icon: "spinner",
          needsAttention: false,
        };
      }
      const elapsed = formatDuration(card.started_at, now, language);
      if (elapsed !== "") {
        return {
          key: "web.status_running_for",
          args: [elapsed],
          tone: "running",
          icon: "spinner",
          needsAttention: false,
        };
      }
      return {
        key: "web.status_running",
        args: [],
        tone: "running",
        icon: "spinner",
        needsAttention: false,
      };
    }

    return {
      key: "web.status_running_no_agent",
      args: [],
      tone: "muted",
      icon: "circle-dashed",
      needsAttention: false,
    };
  }

  if ((card.state === "backlog" || card.state === "todo") && card.flow?.status === "active") {
    const startState = card.flow.start?.state;
    const reason = (card.flow.start?.reason ?? card.flow.reason ?? "").trim();
    if (startState === "waiting") {
      if (reason === "") {
        return {
          key: "web.status_queued",
          args: [],
          tone: "muted",
          icon: "clock",
          needsAttention: false,
        };
      }
      const reasonKey = WAITING_REASON_KEYS[reason];
      if (reasonKey) {
        return {
          key: "web.status_queued_reason",
          args: [],
          reasonKey,
          tone: "muted",
          icon: "clock",
          needsAttention: false,
        };
      }
      return {
        key: "web.status_queued_unknown",
        args: [reason],
        tone: "muted",
        icon: "clock",
        needsAttention: false,
      };
    }
    if (startState === "ready" || startState === "starting") {
      return {
        key: "web.status_starting",
        args: [],
        tone: "muted",
        icon: "play",
        needsAttention: false,
      };
    }
    if (startState === "retry") {
      return {
        key: "web.status_retry",
        args: [],
        tone: "muted",
        icon: "refresh",
        needsAttention: false,
      };
    }
    if (startState === "blocked") {
      if (reason === "") {
        return {
          key: "web.status_blocked",
          args: [],
          tone: "attention",
          icon: "warning",
          needsAttention: true,
        };
      }
      const reasonKey = BLOCKED_REASON_KEYS[reason];
      if (reasonKey) {
        return {
          key: "web.status_blocked_reason",
          args: [],
          reasonKey,
          tone: "attention",
          icon: "warning",
          needsAttention: true,
        };
      }
      return {
        key: "web.status_blocked_unknown",
        args: [reason],
        tone: "attention",
        icon: "warning",
        needsAttention: true,
      };
    }
  }

  if (card.state === "handed_off") {
    return {
      key: "web.status_handed_off",
      args: [],
      tone: "muted",
      icon: "arrow-right",
      needsAttention: false,
    };
  }

  if (card.state === "done" && card.result && card.result !== "completed") {
    const resultKey = RESULT_KEYS[card.result];
    if (resultKey) {
      return {
        key: resultKey,
        args: [],
        tone: "muted",
        icon: "info",
        needsAttention: false,
      };
    }
    return {
      key: "web.status_result_unknown",
      args: [card.result],
      tone: "muted",
      icon: "info",
      needsAttention: false,
    };
  }

  return null;
}

export function formatCardStatus(info: CardStatusInfo, t: (key: string, ...args: (string | number)[]) => string): string {
  if (info.reasonKey) {
    return t(info.key, t(info.reasonKey));
  }
  return t(info.key, ...info.args);
}

export function cardExecutor(card: Card): { agent: string; host: string } | null {
  if (card.state === "done" || card.state === "archived" || card.state === "trash") {
    return null;
  }
  const hasStandingClaim = card.claim !== undefined && card.claim.status !== "released";
  const activeState = card.state === "working" || card.state === "review" || card.state === "handed_off";
  const agent = (hasStandingClaim ? card.claim?.owner : "") || (activeState || hasStandingClaim ? card.owner ?? "" : "");
  let host = hasStandingClaim ? card.claim?.host ?? "" : "";
  if (host === "" && activeState && card.execution_label) {
    const at = card.execution_label.indexOf("@");
    if (at >= 0) {
      host = card.execution_label.slice(at + 1);
    }
  }
  if (agent === "" && host === "") {
    return null;
  }
  return { agent, host };
}
