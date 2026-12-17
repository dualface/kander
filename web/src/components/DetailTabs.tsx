import { useState, type KeyboardEvent } from "react";
import type { ApiClient } from "../api";
import { useI18n } from "../i18n";
import type { TaskDetail } from "../types";
import { Decisions } from "./Decisions";
import { DocumentView, OVERVIEW_PATH } from "./DocumentView";
import { Timeline } from "./Timeline";

interface DetailTabsProps {
  api: ApiClient;
  project: string;
  detail: TaskDetail;
  tick: number;
  historyEnabled: boolean;
}

interface Tab {
  id: string;
  label: string;
}

export function DetailTabs({ api, project, detail, tick, historyEnabled }: DetailTabsProps) {
  const { t } = useI18n();
  const documents = detail.documents.length > 0 ? detail.documents : [{ path: OVERVIEW_PATH, label: OVERVIEW_PATH }];
  const tabs: Tab[] = [
    ...documents.map((doc) => ({ id: `doc:${doc.path}`, label: doc.label || doc.path })),
    { id: "decisions", label: `${t("web.tab_decisions")} (${detail.decisions.length})` },
    { id: "activity", label: t("web.tab_activity") },
  ];
  const [chosen, setChosen] = useState(tabs[0].id);
  const active = tabs.some((tab) => tab.id === chosen) ? chosen : tabs[0].id;
  const prefix = `tab-${detail.task_id}`;

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const index = tabs.findIndex((tab) => tab.id === active);
    let next = index;
    if (event.key === "ArrowRight") {
      next = (index + 1) % tabs.length;
    } else if (event.key === "ArrowLeft") {
      next = (index - 1 + tabs.length) % tabs.length;
    } else if (event.key === "Home") {
      next = 0;
    } else if (event.key === "End") {
      next = tabs.length - 1;
    } else {
      return;
    }
    event.preventDefault();
    setChosen(tabs[next].id);
    document.getElementById(`${prefix}-${next}`)?.focus();
  };

  return (
    <div className="detail-tabs">
      <div className="tablist" role="tablist" aria-label={t("web.tabs_label")} onKeyDown={onKeyDown}>
        {tabs.map((tab, index) => (
          <button key={tab.id} id={`${prefix}-${index}`} type="button" role="tab" className="tab" aria-selected={tab.id === active} aria-controls={`${prefix}-panel`} tabIndex={tab.id === active ? 0 : -1} onClick={() => setChosen(tab.id)}>
            {tab.label}
          </button>
        ))}
      </div>
      <div id={`${prefix}-panel`} className="tabpanel" role="tabpanel" aria-labelledby={`${prefix}-${tabs.findIndex((tab) => tab.id === active)}`}>
        {active.startsWith("doc:") && <DocumentView api={api} project={project} detail={detail} path={active.slice(4)} tick={tick} />}
        {active === "decisions" && <Decisions decisions={detail.decisions} />}
        {active === "activity" && <Timeline api={api} project={project} taskId={detail.task_id} tick={tick} enabled={historyEnabled} />}
      </div>
    </div>
  );
}
