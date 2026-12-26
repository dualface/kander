import { ApiError, errorMessage } from "../api";

export type TranslateFn = (key: string, ...args: Array<string | number>) => string;

export function formatActionError(failure: unknown, t: TranslateFn): string {
  if (failure instanceof ApiError) {
    switch (failure.code) {
      case "revision_conflict":
        return t("web.action_err_revision_conflict");
      case "busy":
        return t("web.action_err_busy");
      case "launcher_not_supported":
        return t("web.action_err_launcher_not_supported");
      case "invalid_state":
        return t("web.action_err_invalid_state");
      case "confirmation_required":
        return t("web.action_err_confirmation_required");
      case "not_local":
        return t("web.action_err_not_local");
      case "readonly_project":
        return t("web.action_err_readonly_project");
      case "config_missing":
        return t("web.action_err_config_missing");
      case "result_unavailable":
        return t("web.issues_err_result_unavailable");
      case "work_not_ready":
        return t("web.issues_err_work_not_ready");
      case "already_bound":
        return t("web.issues_err_already_bound");
      case "not_bound":
        return t("web.issues_err_not_bound");
      case "import_conflict":
        return t("web.issues_err_import_conflict");
    }
  }
  return errorMessage(failure);
}
