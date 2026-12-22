import { useState } from "react";
import type { ApiClient } from "../api";
import { useI18n } from "../i18n";
import type { TaskDetail } from "../types";
import { SegmentedControl, type SegmentOption } from "../ui";
import { Decisions } from "./Decisions";
import { DocumentView, OVERVIEW_PATH } from "./DocumentView";
import { Timeline } from "./Timeline";

export const SOURCE_ISSUE_JSON_PATH = "source/github-issue.json";

const DOC_LABEL_KEYS: Record<string, string> = {
  "spec.md": "web.tab_overview",
  "plan.md": "web.tab_plan",
  "report.md": "web.tab_report",
  "request.md": "web.tab_request",
  "source/github-issue.md": "web.tab_source_issue",
};

interface DetailTabsProps {
  api: ApiClient;
  project: string;
  detail: TaskDetail;
  tick: number;
  historyEnabled: boolean;
}

export function DetailTabs({ api, project, detail, tick, historyEnabled }: DetailTabsProps) {
  const { t } = useI18n();
  const rawDocs = detail.documents.filter((doc) => doc.path !== SOURCE_ISSUE_JSON_PATH);
  const hasOverview = rawDocs.some((doc) => doc.path === OVERVIEW_PATH);
  const documents = hasOverview ? rawDocs : [{ path: OVERVIEW_PATH, label: OVERVIEW_PATH }, ...rawDocs];

  const options: SegmentOption[] = [
    ...documents.map((doc) => {
      const labelKey = DOC_LABEL_KEYS[doc.path];
      return {
        value: `doc:${doc.path}`,
        label: labelKey ? t(labelKey) : doc.label || doc.path,
      };
    }),
    { value: "decisions", label: t("web.tab_decisions"), count: detail.decisions.length },
    { value: "activity", label: t("web.tab_activity") },
  ];

  const [chosen, setChosen] = useState(options[0].value);
  const active = options.some((opt) => opt.value === chosen) ? chosen : options[0].value;
  const activeIndex = Math.max(
    0,
    options.findIndex((opt) => opt.value === active),
  );
  const prefix = `tab-${detail.task_id}`;

  return (
    <div className="detail-tabs">
      <div className="detail-tabs-scroll">
        <SegmentedControl
          options={options}
          value={active}
          onChange={setChosen}
          label={t("web.tabs_label")}
          idPrefix={prefix}
          className="detail-segmented"
        />
      </div>
      <div id={`${prefix}-panel`} className="tabpanel" role="tabpanel" aria-labelledby={`${prefix}-${activeIndex}`}>
        {active.startsWith("doc:") && (
          <DocumentView api={api} project={project} detail={detail} path={active.slice(4)} tick={tick} />
        )}
        {active === "decisions" && <Decisions decisions={detail.decisions} />}
        {active === "activity" && (
          <Timeline api={api} project={project} taskId={detail.task_id} tick={tick} enabled={historyEnabled} />
        )}
      </div>
    </div>
  );
}
