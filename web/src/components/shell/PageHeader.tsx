import type { ReactNode, RefObject } from "react";
import { useI18n } from "../../i18n";
import { IconButton, Menu, SearchField, type MenuGroup } from "../../ui";

export interface PageHeaderProps {
  title: string;
  summary?: ReactNode;
  showSidebarButton: boolean;
  sidebarOpen: boolean;
  sidebarId: string;
  sidebarButtonRef: RefObject<HTMLButtonElement | null>;
  onOpenSidebar: () => void;
  showBackButton?: boolean;
  backLabel?: string;
  onBack?: () => void;
  showSearch: boolean;
  searchValue: string;
  searchLabel: string;
  searchPlaceholder: string;
  searchRef?: RefObject<HTMLInputElement | null>;
  onSearchChange: (value: string) => void;
  moreGroups?: readonly MenuGroup[];
}

export function PageHeader({
  title,
  summary,
  showSidebarButton,
  sidebarOpen,
  sidebarId,
  sidebarButtonRef,
  onOpenSidebar,
  showBackButton = false,
  backLabel,
  onBack,
  showSearch,
  searchValue,
  searchLabel,
  searchPlaceholder,
  searchRef,
  onSearchChange,
  moreGroups,
}: PageHeaderProps) {
  const { t } = useI18n();
  const hasMore = Boolean(moreGroups && moreGroups.some((group) => group.items.length > 0));

  return (
    <header className="page-header">
      {showBackButton && onBack ? (
        <IconButton
          icon="back"
          variant="floating"
          size="md"
          label={backLabel ?? t("web.settings_back")}
          onClick={onBack}
        />
      ) : (
        showSidebarButton && (
          <IconButton
            ref={sidebarButtonRef}
            icon="sidebar"
            variant="floating"
            size="md"
            label={t("web.sidebar_open")}
            aria-expanded={sidebarOpen}
            aria-controls={sidebarId}
            onClick={onOpenSidebar}
          />
        )
      )}

      <div className="page-header-title">
        <h1 className="page-header-heading">{title}</h1>
        {summary !== undefined && summary !== null && <div className="page-header-summary">{summary}</div>}
      </div>

      {showSearch && (
        <SearchField
          ref={searchRef}
          className="page-header-search"
          value={searchValue}
          onChange={onSearchChange}
          label={searchLabel}
          placeholder={searchPlaceholder}
        />
      )}

      {hasMore && moreGroups && (
        <Menu
          label={t("web.more_actions")}
          align="end"
          groups={moreGroups}
          renderTrigger={({ ref, open, props }) => (
            <IconButton
              ref={ref}
              {...props}
              icon="more"
              variant="floating"
              size="md"
              pressed={open}
              label={t("web.more_actions")}
            />
          )}
        />
      )}
    </header>
  );
}
