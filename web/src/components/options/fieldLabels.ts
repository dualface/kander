import type { OptionChoice, OptionField } from "../../typesSettings";

export type Translate = (key: string, ...args: Array<string | number>) => string;

export type FieldContextKind = "tier" | "chat" | "scale";

export interface FieldLabelSpec {
  known: boolean;
  labelKey?: string;
  roleArg?: string;
  descriptionKey?: string;
  contextKind?: FieldContextKind;
  contextValue?: string;
  configKey: string;
}

export interface ResolvedFieldText {
  known: boolean;
  title: string;
  accessibleLabel: string;
  description?: string;
  configKey: string;
}

const KNOWN_TIERS = new Set(["frontier", "hard", "standard", "routine"]);
const KNOWN_SCALES = new Set(["large", "small"]);
const KNOWN_REVIEW_MODES = new Set(["separate", "combined"]);
const KNOWN_STAGE_MODES = new Set(["auto", "required", "self", "skip"]);
const KNOWN_GIT_MODES = new Set(["main-develop", "main-only"]);
const KNOWN_ISSUE_MODES = new Set(["auto", "ask", "off"]);
const KNOWN_LAUNCHERS = new Set(["auto", "foreground", "console"]);

export function formatTierName(tier: string, t: Translate): string {
  if (KNOWN_TIERS.has(tier)) {
    return t(`web.opt_tier_${tier}`);
  }
  return tier;
}

export function formatScaleName(scale: string, t: Translate): string {
  if (KNOWN_SCALES.has(scale)) {
    return t(`web.opt_scale_${scale}`);
  }
  return scale;
}

export function formatRoleName(role: string, t: Translate): string {
  if (role === "PMQA+Security") {
    return t("web.opt_role_combined");
  }
  return role;
}

export function resolveFieldLabel(field: Pick<OptionField, "id" | "target">): FieldLabelSpec {
  const { id, target } = field;
  switch (id) {
    case "language":
      return { known: true, labelKey: "web.opt_lbl_language", descriptionKey: "web.opt_desc_language", configKey: id };
    case "agent_language":
      return { known: true, labelKey: "web.opt_lbl_agent_language", descriptionKey: "web.opt_desc_agent_language", configKey: id };
    case "launcher":
      return { known: true, labelKey: "web.opt_lbl_launcher", descriptionKey: "web.opt_desc_launcher", configKey: id };
    case "extended_launch_timeouts":
      return {
        known: true,
        labelKey: "web.opt_lbl_extended_launch_timeouts",
        descriptionKey: "web.opt_desc_extended_launch_timeouts",
        configKey: id,
      };
    case "auto_dismiss":
      return { known: true, labelKey: "web.opt_lbl_auto_dismiss", descriptionKey: "web.opt_desc_auto_dismiss", configKey: id };
    case "executor_code_mode":
      return {
        known: true,
        labelKey: "web.opt_lbl_executor_code_mode",
        descriptionKey: "web.opt_desc_executor_code_mode",
        configKey: id,
      };
    case "git.branch_mode":
      return {
        known: true,
        labelKey: "web.opt_lbl_git_branch_mode",
        descriptionKey: "web.opt_desc_git_branch_mode",
        configKey: id,
      };
    case "issue.result_on_done":
      return {
        known: true,
        labelKey: "web.opt_lbl_issue_result_on_done",
        descriptionKey: "web.opt_desc_issue_result_on_done",
        configKey: id,
      };
  }

  const parts = id.split(".");
  if (parts[0] === "execution" && parts.length === 3 && (parts[1] === "agent" || parts[1] === "model" || parts[1] === "effort") && parts[2] !== "") {
    return {
      known: true,
      labelKey: `web.opt_lbl_${parts[1]}`,
      contextKind: "tier",
      contextValue: target?.tier || parts[2],
      configKey: id,
    };
  }

  if (parts[0] === "chat" && parts.length === 2 && (parts[1] === "agent" || parts[1] === "model" || parts[1] === "effort")) {
    return {
      known: true,
      labelKey: `web.opt_lbl_${parts[1]}`,
      contextKind: "chat",
      configKey: id,
    };
  }

  if (parts[0] === "review" && parts.length === 3 && parts[1] === "mode" && parts[2] !== "") {
    return {
      known: true,
      labelKey: "web.opt_lbl_review_mode",
      descriptionKey: "web.opt_desc_review_mode",
      contextKind: "scale",
      contextValue: target?.scale || parts[2],
      configKey: id,
    };
  }

  if (
    parts[0] === "review" &&
    parts.length === 4 &&
    (parts[1] === "reviewer" || parts[1] === "model" || parts[1] === "effort") &&
    parts[2] !== "" &&
    parts[3] !== ""
  ) {
    return {
      known: true,
      labelKey: `web.opt_lbl_review_${parts[1]}`,
      roleArg: target?.role || parts[3],
      contextKind: "scale",
      contextValue: target?.scale || parts[2],
      configKey: id,
    };
  }

  if (parts[0] === "review_stages" && parts.length === 3 && parts[1] !== "" && parts[2] !== "") {
    return {
      known: true,
      labelKey: "web.opt_lbl_review_stage",
      roleArg: target?.role || parts[2],
      contextKind: "scale",
      contextValue: target?.scale || parts[1],
      configKey: id,
    };
  }

  return { known: false, configKey: id };
}

export function formatFieldText(field: Pick<OptionField, "id" | "target">, t: Translate): ResolvedFieldText {
  const spec = resolveFieldLabel(field);
  if (!spec.known || !spec.labelKey) {
    return {
      known: false,
      title: field.id,
      accessibleLabel: field.id,
      configKey: field.id,
    };
  }

  const title = spec.roleArg !== undefined ? t(spec.labelKey, formatRoleName(spec.roleArg, t)) : t(spec.labelKey);
  let context = "";
  if (spec.contextKind === "tier" && spec.contextValue) {
    context = formatTierName(spec.contextValue, t);
  } else if (spec.contextKind === "chat") {
    context = t("web.opt_grp_chat");
  } else if (spec.contextKind === "scale" && spec.contextValue) {
    context = formatScaleName(spec.contextValue, t);
  }

  const accessibleLabel = context !== "" ? t("web.opt_field_ctx_label", title, context) : title;
  const description = spec.descriptionKey ? t(spec.descriptionKey) : undefined;
  return {
    known: true,
    title,
    accessibleLabel,
    description,
    configKey: spec.configKey,
  };
}

export function formatChoiceLabel(fieldId: string, choice: OptionChoice, t: Translate): string {
  const { value, label } = choice;
  if (fieldId.startsWith("review.mode.") && KNOWN_REVIEW_MODES.has(value)) {
    return t(`web.opt_val_review_${value}`);
  }
  if (fieldId.startsWith("review_stages.") && KNOWN_STAGE_MODES.has(value)) {
    return t(`web.opt_val_stage_${value}`);
  }
  if (fieldId === "git.branch_mode" && KNOWN_GIT_MODES.has(value)) {
    return t(`web.opt_val_git_${value.replace("-", "_")}`);
  }
  if (fieldId === "issue.result_on_done" && KNOWN_ISSUE_MODES.has(value)) {
    return t(`web.opt_val_issue_${value}`);
  }
  if (fieldId === "launcher" && KNOWN_LAUNCHERS.has(value)) {
    return t(`web.opt_val_launcher_${value}`);
  }
  if (value === "" && label.trim() === "") {
    return t("web.opt_val_default");
  }
  return label || value;
}

export function formatIgnoredReason(kind: string, t: Translate): string {
  switch (kind) {
    case "field":
    case "unknown_key":
      return t("web.opt_ignored_reason_field");
    case "agent":
      return t("web.opt_ignored_reason_agent");
    case "misplaced_field":
      return t("web.opt_ignored_reason_misplaced_field");
    case "legacy_agent_field":
      return t("web.opt_ignored_reason_legacy_agent_field");
    default:
      return kind;
  }
}

export function dependentAgentFieldId(field: Pick<OptionField, "id">): string | null {
  const parts = field.id.split(".");
  if (parts[0] === "execution" && parts.length === 3 && (parts[1] === "model" || parts[1] === "effort") && parts[2] !== "") {
    return `execution.agent.${parts[2]}`;
  }
  if (parts[0] === "chat" && parts.length === 2 && (parts[1] === "model" || parts[1] === "effort")) {
    return "chat.agent";
  }
  if (parts[0] === "review" && parts.length === 4 && (parts[1] === "model" || parts[1] === "effort") && parts[2] !== "" && parts[3] !== "") {
    return `review.reviewer.${parts[2]}.${parts[3]}`;
  }
  return null;
}
