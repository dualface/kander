import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import webCn from "../../../internal/i18n/locales/web/zh-CN.json";
import webEn from "../../../internal/i18n/locales/web/en.json";
import webJa from "../../../internal/i18n/locales/web/ja.json";
import { I18nProvider } from "../i18n";
import dialogCss from "../styles/dialog.css?raw";
import uiCss from "../styles/ui.css?raw";
import {
  Banner,
  Button,
  Disclosure,
  EmptyState,
  FilterChip,
  GroupedList,
  IconButton,
  ListRow,
  ProgressBar,
  SearchField,
  SegmentedControl,
  Spinner,
  Switch,
  TextField,
} from "../ui";

describe("Button and IconButton", () => {
  it("renders all button variants and busy state", async () => {
    const onClick = vi.fn();
    const { rerender } = render(
      <div>
        <Button variant="primary" onClick={onClick}>
          Primary
        </Button>
        <Button variant="secondary">Secondary</Button>
        <Button variant="soft" icon="plus">
          Soft
        </Button>
        <Button variant="danger">Danger</Button>
        <Button variant="text">Text</Button>
      </div>,
    );

    expect(screen.getByRole("button", { name: "Primary" })).toHaveClass("ui-btn-primary");
    expect(screen.getByRole("button", { name: "Secondary" })).toHaveClass("ui-btn-secondary");
    expect(screen.getByRole("button", { name: "Soft" })).toHaveClass("ui-btn-soft");
    expect(screen.getByRole("button", { name: "Danger" })).toHaveClass("ui-btn-danger");
    expect(screen.getByRole("button", { name: "Text" })).toHaveClass("ui-btn-text");

    await userEvent.click(screen.getByRole("button", { name: "Primary" }));
    expect(onClick).toHaveBeenCalledTimes(1);

    rerender(
      <Button variant="primary" busy onClick={onClick}>
        Saving
      </Button>,
    );
    const busyBtn = screen.getByRole("button", { name: "Saving" });
    expect(busyBtn).toBeDisabled();
    expect(busyBtn).toHaveAttribute("aria-busy", "true");
    expect(busyBtn.querySelector('[data-icon="spinner"]')).not.toBeNull();
  });

  it("renders IconButton with accessible label and pressed state", async () => {
    const onClick = vi.fn();
    render(<IconButton icon="more" label="More actions" variant="floating" pressed onClick={onClick} />);
    const btn = screen.getByRole("button", { name: "More actions" });
    expect(btn).toHaveClass("ui-icon-btn-floating", "ui-icon-btn-pressed");
    await userEvent.click(btn);
    expect(onClick).toHaveBeenCalledTimes(1);
  });
});

describe("SegmentedControl, FilterChip, and Switch", () => {
  it("navigates SegmentedControl with click and keyboard arrows", async () => {
    const onChange = vi.fn();
    render(
      <SegmentedControl
        label="Scope"
        value="project"
        onChange={onChange}
        options={[
          { value: "project", label: "Project", count: 3 },
          { value: "disabled", label: "Disabled", disabled: true },
          { value: "global", label: "Global" },
        ]}
      />,
    );

    const projectTab = screen.getByRole("tab", { name: /Project/ });
    const globalTab = screen.getByRole("tab", { name: "Global" });
    expect(projectTab).toHaveAttribute("aria-selected", "true");
    expect(globalTab).toHaveAttribute("aria-selected", "false");

    projectTab.focus();
    await userEvent.keyboard("{ArrowRight}");
    expect(onChange).toHaveBeenCalledWith("global");

    await userEvent.keyboard("{Home}");
    expect(onChange).toHaveBeenCalledWith("project");

    await userEvent.keyboard("{End}");
    expect(onChange).toHaveBeenCalledWith("global");
  });

  it("supports toggleable and removable FilterChip", async () => {
    const onToggle = vi.fn();
    const onRemove = vi.fn();
    render(
      <div>
        <FilterChip label="Working" count={4} selected onClick={onToggle} />
        <FilterChip label="bug" onRemove={onRemove} removeLabel="Remove bug" />
      </div>,
    );

    const toggleChip = screen.getByRole("button", { name: /Working/ });
    expect(toggleChip).toHaveAttribute("aria-pressed", "true");
    await userEvent.click(toggleChip);
    expect(onToggle).toHaveBeenCalledTimes(1);

    await userEvent.click(screen.getByRole("button", { name: "Remove bug" }));
    expect(onRemove).toHaveBeenCalledTimes(1);
  });

  it("toggles Switch with aria-checked", async () => {
    const onChange = vi.fn();
    render(<Switch checked={false} onChange={onChange} label="Auto refresh" description="Reload on events" />);
    const sw = screen.getByRole("switch", { name: "Auto refresh" });
    expect(sw).toHaveAttribute("aria-checked", "false");
    await userEvent.click(sw);
    expect(onChange).toHaveBeenCalledWith(true);
  });
});

describe("TextField and SearchField", () => {
  it("associates label, hint, and error on single-line and multiline TextField", async () => {
    const onChange = vi.fn();
    render(
      <div>
        <TextField label="Reason" value="abc" onChange={onChange} hint="Why archive?" error="Too short" />
        <TextField label="Notes" multiline rows={3} value="" onChange={onChange} />
      </div>,
    );

    const input = screen.getByLabelText("Reason");
    expect(input).toHaveAttribute("aria-invalid", "true");
    expect(input).toHaveAccessibleDescription("Why archive? Too short");
    await userEvent.type(input, "d");
    expect(onChange).toHaveBeenCalledWith("abcd");

    const textarea = screen.getByLabelText("Notes");
    expect(textarea.tagName).toBe("TEXTAREA");
  });

  it("clears SearchField when clear button is clicked and localizes default clear label", async () => {
    const onChange = vi.fn();
    render(<SearchField label="Search tasks" value="alpha" onChange={onChange} clearLabel="Clear search" />);
    expect(screen.getByRole("searchbox", { name: "Search tasks" })).toHaveValue("alpha");
    await userEvent.click(screen.getByRole("button", { name: "Clear search" }));
    expect(onChange).toHaveBeenCalledWith("");

    for (const [lang, bundle, expected] of [
      ["en", webEn, webEn["web.clear"]],
      ["cn", webCn, webCn["web.clear"]],
      ["ja", webJa, webJa["web.clear"]],
    ] as const) {
      const { unmount } = render(
        <I18nProvider language={lang} bundle={bundle}>
          <SearchField label="Search" value="query" onChange={vi.fn()} />
        </I18nProvider>,
      );
      expect(screen.getByRole("button", { name: expected })).toBeInTheDocument();
      unmount();
    }
  });
});

describe("GroupedList, ListRow, and Disclosure", () => {
  it("renders static and clickable ListRow inside GroupedList", async () => {
    const onClick = vi.fn();
    render(
      <GroupedList title="Details" footer="Footer text">
        <ListRow title="Type" value="Feature" icon="board" />
        <ListRow title="Delete item" subtitle="Permanent" danger chevron onClick={onClick} />
      </GroupedList>,
    );

    expect(screen.getByRole("heading", { name: "Details" })).toBeInTheDocument();
    expect(screen.getByText("Feature")).toBeInTheDocument();
    expect(screen.getByText("Footer text")).toBeInTheDocument();

    const rowBtn = screen.getByRole("button", { name: /Delete item/ });
    expect(rowBtn).toHaveClass("ui-list-row-danger");
    await userEvent.click(rowBtn);
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it("expands and collapses Disclosure with aria-expanded", async () => {
    render(
      <Disclosure title="Ignored keys" meta="2 items">
        <p>Hidden details</p>
      </Disclosure>,
    );

    const trigger = screen.getByRole("button", { name: /Ignored keys/ });
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    expect(screen.getByText("Hidden details")).not.toBeVisible();

    await userEvent.click(trigger);
    expect(trigger).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByText("Hidden details")).toBeVisible();
  });
});

describe("Banner, EmptyState, Spinner, and ProgressBar", () => {
  it("renders Banner with alert role for errors and status for info/warning", () => {
    render(
      <div>
        <Banner tone="info">Info banner</Banner>
        <Banner tone="warning">Warning banner</Banner>
        <Banner tone="error">Error banner</Banner>
      </div>,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("Error banner");
    expect(screen.getAllByRole("status")).toHaveLength(2);
  });

  it("renders EmptyState, Spinner, and clamped ProgressBar", () => {
    render(
      <div>
        <EmptyState icon="board" title="No tasks" description="Create a card to begin." action={<Button>New</Button>} />
        <Spinner size="panel" label="Loading board" />
        <ProgressBar value={120} max={100} label="Acceptance progress" tone="success" />
      </div>,
    );

    expect(screen.getByRole("heading", { name: "No tasks" })).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("Loading board");
    const bar = screen.getByRole("progressbar", { name: "Acceptance progress" });
    expect(bar).toHaveAttribute("aria-valuenow", "100");
    expect(bar).toHaveAttribute("aria-valuemax", "100");
  });
});

describe("ui.css and dialog.css design constraints", () => {
  it("uses only allowed font sizes and includes reduced-motion rules", () => {
    const allowed = new Set([
      "var(--font-size-11)",
      "var(--font-size-12)",
      "var(--font-size-13)",
      "var(--font-size-15)",
      "var(--font-size-17)",
      "var(--font-size-24)",
      "var(--font-size-28)",
      "var(--font-size-34)",
    ]);
    for (const [name, css] of [
      ["ui.css", uiCss],
      ["dialog.css", dialogCss],
    ] as const) {
      for (const match of css.matchAll(/font-size:\s*([^;]+);/g)) {
        expect(allowed.has(match[1].trim()), `${name}: unexpected font-size: ${match[1]}`).toBe(true);
      }
    }
    expect(dialogCss).toContain("@media (prefers-reduced-motion: reduce)");
    expect(uiCss).toContain("calc(var(--size-toggle-height) - var(--space-2) * 2)");
    expect(uiCss).toContain("calc(var(--size-toggle-width) - var(--size-toggle-height))");
  });
});
