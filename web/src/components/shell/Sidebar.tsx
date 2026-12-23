import { useEffect, useId, useRef, type KeyboardEvent as ReactKeyboardEvent } from "react";
import { createPortal } from "react-dom";
import { useI18n } from "../../i18n";
import type { ProjectEntry } from "../../types";
import type { AppView } from "../../typesSettings";
import { Icon, IconButton } from "../../ui";
import { focusables, isComposingKey, isTopOverlay, popOverlay, pushOverlay, trapTabKey } from "../../ui/overlay";

export interface SidebarProps {
  id: string;
  mode: "permanent" | "drawer";
  open: boolean;
  onClose: (restoreFocus: boolean) => void;
  view: AppView;
  onSelectView: (view: AppView) => void;
  projects: ProjectEntry[];
  selectedProjectId: string;
  onSelectProject: (id: string) => void;
  readOnly: boolean;
  attentionCount?: number;
  chatEnabled: boolean;
  onChat: () => void;
  onShowShortcuts: () => void;
}

const TILE_VARIANTS = 5;

export function Sidebar({
  id,
  mode,
  open,
  onClose,
  view,
  onSelectView,
  projects,
  selectedProjectId,
  onSelectProject,
  readOnly,
  attentionCount = 0,
  chatEnabled,
  onChat,
  onShowShortcuts,
}: SidebarProps) {
  const { t } = useI18n();
  const projectsHeadingId = useId();
  const attentionBadgeId = useId();
  const drawerRef = useRef<HTMLDivElement>(null);
  const overlayIdRef = useRef<symbol>(Symbol("sidebar-drawer"));
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;

  const isDrawerOpen = mode === "drawer" && open;

  useEffect(() => {
    if (!isDrawerOpen) {
      return;
    }
    const overlayId = overlayIdRef.current;
    pushOverlay(overlayId);

    const root = drawerRef.current;
    if (root) {
      const target = focusables(root)[0] ?? root;
      target.focus();
    }

    const onWindowKeyDown = (event: KeyboardEvent) => {
      if (!isTopOverlay(overlayId) || isComposingKey(event)) {
        return;
      }
      if (event.key === "Escape") {
        event.preventDefault();
        event.stopImmediatePropagation();
        onCloseRef.current(true);
        return;
      }
      if (event.key === "Tab") {
        trapTabKey(event, drawerRef.current);
      }
    };

    window.addEventListener("keydown", onWindowKeyDown, true);
    return () => {
      popOverlay(overlayId);
      window.removeEventListener("keydown", onWindowKeyDown, true);
    };
  }, [isDrawerOpen]);

  const closeAfterSelect = () => {
    if (mode === "drawer") {
      onClose(false);
    }
  };

  const onDrawerKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      onClose(true);
      return;
    }
    trapTabKey(event, drawerRef.current);
  };

  const content = (
    <>
      <div className="sidebar-top">
        <span className="sidebar-brand">Kander</span>
        <div className="sidebar-top-actions">
          {chatEnabled && (
            <IconButton
              icon="plus"
              variant="floating"
              size="md"
              label={t("web.chat_button")}
              title={t("web.chat_button")}
              disabled={readOnly}
              onClick={() => {
                closeAfterSelect();
                onChat();
              }}
            />
          )}
          {mode === "drawer" && (
            <IconButton
              icon="close"
              variant="ghost"
              size="md"
              label={t("web.sidebar_close")}
              onClick={() => onClose(true)}
            />
          )}
        </div>
      </div>

      <nav className="sidebar-nav" aria-label={t("web.nav_label")}>
        <button
          type="button"
          className={view === "projects" ? "sidebar-item sidebar-item-active" : "sidebar-item"}
          aria-current={view === "projects" ? "page" : undefined}
          onClick={() => {
            closeAfterSelect();
            onSelectView("projects");
          }}
        >
          <Icon name="grid" size={18} className="sidebar-item-icon" />
          <span className="sidebar-item-label">{t("web.nav_projects")}</span>
        </button>
        <button
          type="button"
          className={view === "inflight" ? "sidebar-item sidebar-item-active" : "sidebar-item"}
          aria-current={view === "inflight" ? "page" : undefined}
          onClick={() => {
            closeAfterSelect();
            onSelectView("inflight");
          }}
        >
          <Icon name="activity" size={18} className="sidebar-item-icon" />
          <span className="sidebar-item-label">{t("web.nav_inflight")}</span>
        </button>
        <button
          type="button"
          className={view === "board" ? "sidebar-item sidebar-item-active" : "sidebar-item"}
          aria-current={view === "board" ? "page" : undefined}
          aria-describedby={attentionCount > 0 ? attentionBadgeId : undefined}
          onClick={() => {
            closeAfterSelect();
            onSelectView("board");
          }}
        >
          <Icon name="board" size={18} className="sidebar-item-icon" />
          <span className="sidebar-item-label">{t("web.nav_board")}</span>
          {attentionCount > 0 && (
            <span className="sidebar-attention-pill" aria-hidden="true">
              {attentionCount}
            </span>
          )}
        </button>
        {attentionCount > 0 && (
          <span id={attentionBadgeId} className="visually-hidden">
            {t("web.attention_heading", attentionCount)}
          </span>
        )}
        <button
          type="button"
          className={view === "issues" ? "sidebar-item sidebar-item-active" : "sidebar-item"}
          aria-current={view === "issues" ? "page" : undefined}
          disabled={readOnly}
          onClick={() => {
            closeAfterSelect();
            onSelectView("issues");
          }}
        >
          <Icon name="issue" size={18} className="sidebar-item-icon" />
          <span className="sidebar-item-label">{t("web.nav_issues")}</span>
        </button>
      </nav>

      <div className="sidebar-projects">
        <div id={projectsHeadingId} className="sidebar-group-heading">
          {t("web.projects_label")}
        </div>
        <ul className="sidebar-project-list" aria-labelledby={projectsHeadingId}>
          {projects.map((item, index) => {
            const active = item.id === selectedProjectId;
            return (
              <li key={item.id}>
                <button
                  type="button"
                  className={active ? "sidebar-item sidebar-project sidebar-project-active" : "sidebar-item sidebar-project"}
                  aria-current={active ? "true" : undefined}
                  onClick={() => {
                    closeAfterSelect();
                    onSelectProject(item.id);
                  }}
                >
                  <span className={`sidebar-project-tile sidebar-tile-${index % TILE_VARIANTS}`} aria-hidden="true">
                    <Icon name="folder" size={16} />
                  </span>
                  <span className="sidebar-item-label">{item.name}</span>
                  {!item.is_local_cwd && (
                    <Icon name="lock" size={14} label={t("web.readonly_badge")} className="sidebar-project-lock" />
                  )}
                </button>
              </li>
            );
          })}
        </ul>
      </div>

      <div className="sidebar-spacer" />

      <div className="sidebar-footer">
        <button
          type="button"
          className="sidebar-item"
          onClick={() => {
            closeAfterSelect();
            onShowShortcuts();
          }}
        >
          <Icon name="keyboard" size={18} className="sidebar-item-icon" />
          <span className="sidebar-item-label">{t("web.nav_shortcuts")}</span>
        </button>
        <button
          type="button"
          className={view === "settings" ? "sidebar-item sidebar-item-active" : "sidebar-item"}
          aria-current={view === "settings" ? "page" : undefined}
          onClick={() => {
            closeAfterSelect();
            onSelectView("settings");
          }}
        >
          <Icon name="settings" size={18} className="sidebar-item-icon" />
          <span className="sidebar-item-label">{t("web.nav_settings")}</span>
        </button>
      </div>
    </>
  );

  if (mode === "permanent") {
    return (
      <aside id={id} className="shell-sidebar" aria-label={t("web.sidebar_label")}>
        {content}
      </aside>
    );
  }

  if (!open) {
    return null;
  }

  return createPortal(
    <div
      className="shell-drawer-scrim"
      onMouseDown={(event) => {
        if (event.target === event.currentTarget) {
          onClose(true);
        }
      }}
    >
      <div
        ref={drawerRef}
        id={id}
        className="shell-sidebar shell-sidebar-drawer"
        role="dialog"
        aria-modal="true"
        aria-label={t("web.sidebar_label")}
        tabIndex={-1}
        onKeyDown={onDrawerKeyDown}
      >
        {content}
      </div>
    </div>,
    document.body,
  );
}
