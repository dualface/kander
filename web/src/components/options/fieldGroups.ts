import type { OptionField } from "../../typesSettings";
import { formatScaleName, formatTierName, type Translate } from "./fieldLabels";

export interface OptionFieldGroup {
  id: string;
  title: string;
  fields: OptionField[];
}

const TIER_ORDER = ["frontier", "hard", "standard", "routine"] as const;
const SCALE_ORDER = ["large", "small"] as const;
const LAUNCH_IDS = new Set(["launcher", "extended_launch_timeouts", "auto_dismiss", "executor_code_mode"]);
const INTERFACE_IDS = new Set(["language", "agent_language"]);
const WORKFLOW_IDS = new Set(["git.branch_mode", "issue.result_on_done"]);

function reviewFieldPriority(id: string): number {
  if (id.startsWith("review.mode.")) {
    return 0;
  }
  if (id.startsWith("review_stages.")) {
    return 1;
  }
  return 2;
}

function addToBucket(buckets: Map<string, OptionField[]>, key: string, field: OptionField): void {
  const existing = buckets.get(key);
  if (existing) {
    existing.push(field);
  } else {
    buckets.set(key, [field]);
  }
}

export function groupOptionFields(sectionIds: readonly string[], fields: readonly OptionField[], t: Translate): OptionFieldGroup[] {
  const buckets = new Map<string, OptionField[]>();
  const extraTiers: string[] = [];
  const extraScales: string[] = [];

  for (const field of fields) {
    const id = field.id;
    const parts = id.split(".");

    if (INTERFACE_IDS.has(id)) {
      addToBucket(buckets, "kander", field);
      continue;
    }

    if (parts[0] === "execution" && parts.length === 3 && (parts[1] === "agent" || parts[1] === "model" || parts[1] === "effort") && parts[2] !== "") {
      const tier = field.target?.tier || parts[2];
      const key = `tier:${tier}`;
      if (!(TIER_ORDER as readonly string[]).includes(tier) && !extraTiers.includes(tier)) {
        extraTiers.push(tier);
      }
      addToBucket(buckets, key, field);
      continue;
    }

    if (parts[0] === "chat" && parts.length === 2 && (parts[1] === "agent" || parts[1] === "model" || parts[1] === "effort")) {
      addToBucket(buckets, "chat", field);
      continue;
    }

    if (LAUNCH_IDS.has(id)) {
      addToBucket(buckets, "launch", field);
      continue;
    }

    if (
      (parts[0] === "review" && parts.length === 3 && parts[1] === "mode" && parts[2] !== "") ||
      (parts[0] === "review" && parts.length === 4 && (parts[1] === "reviewer" || parts[1] === "model" || parts[1] === "effort") && parts[2] !== "" && parts[3] !== "") ||
      (parts[0] === "review_stages" && parts.length === 3 && parts[1] !== "" && parts[2] !== "")
    ) {
      const scale = field.target?.scale || (parts[0] === "review_stages" ? parts[1] : parts[2]);
      const key = `scale:${scale}`;
      if (!(SCALE_ORDER as readonly string[]).includes(scale) && !extraScales.includes(scale)) {
        extraScales.push(scale);
      }
      addToBucket(buckets, key, field);
      continue;
    }

    if (WORKFLOW_IDS.has(id)) {
      addToBucket(buckets, "workflow", field);
      continue;
    }

    addToBucket(buckets, "other", field);
  }

  const orderedKeys: Array<{ key: string; title: string; sortReview?: boolean }> = [];

  if (sectionIds.includes("interface")) {
    orderedKeys.push({ key: "kander", title: t("web.opt_grp_kander") });
  }
  if (sectionIds.includes("execution")) {
    for (const tier of [...TIER_ORDER, ...extraTiers]) {
      orderedKeys.push({ key: `tier:${tier}`, title: formatTierName(tier, t) });
    }
    orderedKeys.push({ key: "chat", title: t("web.opt_grp_chat") });
    orderedKeys.push({ key: "launch", title: t("web.opt_grp_launch") });
  }
  if (sectionIds.includes("review") || sectionIds.includes("review_stages")) {
    for (const scale of [...SCALE_ORDER, ...extraScales]) {
      orderedKeys.push({ key: `scale:${scale}`, title: formatScaleName(scale, t), sortReview: true });
    }
  }
  if (sectionIds.includes("workflow")) {
    orderedKeys.push({ key: "workflow", title: t("web.opt_grp_workflow") });
  }

  const seen = new Set(orderedKeys.map((item) => item.key));
  for (const key of buckets.keys()) {
    if (key === "other" || seen.has(key)) {
      continue;
    }
    if (key === "kander") {
      orderedKeys.push({ key, title: t("web.opt_grp_kander") });
    } else if (key === "chat") {
      orderedKeys.push({ key, title: t("web.opt_grp_chat") });
    } else if (key === "launch") {
      orderedKeys.push({ key, title: t("web.opt_grp_launch") });
    } else if (key === "workflow") {
      orderedKeys.push({ key, title: t("web.opt_grp_workflow") });
    } else if (key.startsWith("tier:")) {
      orderedKeys.push({ key, title: formatTierName(key.slice(5), t) });
    } else if (key.startsWith("scale:")) {
      orderedKeys.push({ key, title: formatScaleName(key.slice(6), t), sortReview: true });
    }
  }
  orderedKeys.push({ key: "other", title: t("web.opt_grp_other") });

  const groups: OptionFieldGroup[] = [];
  for (const spec of orderedKeys) {
    const items = buckets.get(spec.key);
    if (!items || items.length === 0) {
      continue;
    }
    const orderedFields = spec.sortReview
      ? [...items].sort((a, b) => reviewFieldPriority(a.id) - reviewFieldPriority(b.id))
      : items;
    groups.push({ id: spec.key, title: spec.title, fields: orderedFields });
  }
  return groups;
}
