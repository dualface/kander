import { useI18n } from "../../i18n";
import { Icon } from "../../ui";

export function ProjectBadge({ isLocal }: { isLocal: boolean }) {
  const { t } = useI18n();
  if (isLocal) {
    return <span className="overview-badge overview-badge-current">{t("web.overview_badge_current")}</span>;
  }
  return (
    <span className="overview-badge overview-badge-readonly">
      <Icon name="lock" size={12} />
      <span>{t("web.readonly_badge")}</span>
    </span>
  );
}
