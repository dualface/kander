import { useI18n } from "../i18n";
import type { TaskDetail } from "../types";
import { Disclosure, ProgressBar } from "../ui";
import { Markdown } from "./Markdown";

export const EXPANDED_SECTION_KEYS = new Set<string>([
  "GOAL",
  "EXPECTED_OUTCOME",
  "ACCEPTANCE_CRITERIA",
  "USER_DECISIONS",
  "SUMMARY",
]);

export const SECTION_LABEL_KEYS: Record<string, string> = {
  GOAL: "web.sec_goal",
  EXPECTED_OUTCOME: "web.sec_expected_outcome",
  ACCEPTANCE_CRITERIA: "web.sec_acceptance_criteria",
  USER_DECISIONS: "web.sec_user_decisions",
  SUMMARY: "web.sec_summary",
  THREAT_MODEL: "web.sec_threat_model",
  OUT_OF_SCOPE: "web.sec_out_of_scope",
  DISCUSSION: "web.sec_discussion",
  IMPLEMENTATION: "web.sec_implementation",
  REVIEWS: "web.sec_reviews",
  DECISIONS: "web.sec_decisions",
  CONTRACT_DECISIONS: "web.sec_contract_decisions",
  CONFIRMATIONS: "web.sec_confirmations",
};

export function OverviewSections({ detail }: { detail: TaskDetail }) {
  const { t } = useI18n();
  const acceptance = detail.acceptance;
  const showAcceptance = acceptance !== undefined && acceptance.total > 0;
  const sections = detail.sections ?? [];
  const visibleSections = sections.filter((section) => section.html.trim() !== "");

  return (
    <div className="detail-overview">
      {showAcceptance && (
        <section className="detail-acceptance" aria-label={t("web.detail_acceptance_progress")}>
          <div className="detail-acceptance-head">
            <span className="detail-acceptance-label">{t("web.detail_acceptance_progress")}</span>
            <span className="detail-acceptance-count">
              {acceptance.done} / {acceptance.total}
            </span>
          </div>
          <ProgressBar
            value={acceptance.done}
            max={acceptance.total}
            label={t("web.detail_acceptance_progress_label", acceptance.done, acceptance.total)}
            tone={acceptance.done >= acceptance.total ? "success" : "accent"}
          />
        </section>
      )}
      {visibleSections.length > 0 ? (
        <div className="detail-sections">
          {visibleSections.map((section, index) => {
            const labelKey = section.key !== "" ? SECTION_LABEL_KEYS[section.key] : undefined;
            const heading = labelKey ? t(labelKey) : section.title;
            const expanded = EXPANDED_SECTION_KEYS.has(section.key);
            const itemKey = `${section.key || section.title}-${index}`;
            if (expanded) {
              return (
                <section key={itemKey} className="detail-section">
                  <h3 className="detail-section-title">{heading}</h3>
                  <Markdown html={section.html} text="" />
                </section>
              );
            }
            return (
              <Disclosure key={itemKey} title={heading} defaultOpen={false} className="detail-section-disclosure">
                <Markdown html={section.html} text="" />
              </Disclosure>
            );
          })}
        </div>
      ) : (
        <Markdown text={detail.text} />
      )}
    </div>
  );
}
