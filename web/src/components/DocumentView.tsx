import type { ApiClient } from "../api";
import { useDocument } from "../hooks/useDocument";
import { useI18n } from "../i18n";
import type { TaskDetail } from "../types";
import { Markdown } from "./Markdown";

interface DocumentViewProps {
  api: ApiClient;
  project: string;
  detail: TaskDetail;
  path: string;
  tick: number;
}

export const OVERVIEW_PATH = "spec.md";

export function DocumentView({ api, project, detail, path, tick }: DocumentViewProps) {
  const { t } = useI18n();
  const inline = path === OVERVIEW_PATH;
  const remote = useDocument(api, project, detail.task_id, path, !inline, tick);
  if (inline) {
    return <Markdown html={detail.html} text={detail.text} />;
  }
  if (remote.error !== "" && !remote.doc) {
    return (
      <p className="inline-error" role="alert">
        {t("web.doc_error", remote.error)}
      </p>
    );
  }
  if (!remote.doc) {
    return <p className="muted">{t("web.doc_loading")}</p>;
  }
  return <Markdown html={remote.doc.html} text={remote.doc.text} />;
}
