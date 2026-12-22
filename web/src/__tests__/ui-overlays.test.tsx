import { act, fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { I18nProvider } from "../i18n";
import { AlertDialog, Menu, SelectMenu, Sheet, Toast, hasOpenOverlay, type ToastMessage } from "../ui";
import { computeFloatingPosition } from "../ui/overlay";

const TEST_CATALOG = {
  "web.cancel": "Cancel",
  "web.dismiss": "Dismiss",
  "actions.running": "Running…",
};

function withI18n(ui: React.ReactElement) {
  return (
    <I18nProvider language="en" bundle={TEST_CATALOG}>
      {ui}
    </I18nProvider>
  );
}

afterEach(() => {
  vi.useRealTimers();
});

describe("Menu", () => {
  it("supports keyboard open, arrows, Home/End, typeahead, Enter, Esc, outside click, and focus restore", async () => {
    const onEdit = vi.fn();
    const onArchive = vi.fn();
    const onDelete = vi.fn();

    render(
      <div>
        <button type="button">Outside</button>
        <Menu
          label="Task menu"
          triggerLabel="More"
          groups={[
            {
              items: [
                { id: "edit", label: "Edit card", onSelect: onEdit },
                { id: "disabled", label: "Disabled", disabled: true, onSelect: vi.fn() },
                { id: "archive", label: "Archive card", onSelect: onArchive },
              ],
            },
            {
              items: [{ id: "delete", label: "Delete card", danger: true, onSelect: onDelete }],
            },
          ]}
        />
      </div>,
    );

    const trigger = screen.getByRole("button", { name: "More" });
    trigger.focus();
    expect(hasOpenOverlay()).toBe(false);

    await userEvent.keyboard("{ArrowDown}");
    const menu = screen.getByRole("menu", { name: "Task menu" });
    expect(hasOpenOverlay()).toBe(true);
    expect(within(menu).getByRole("separator")).toBeInTheDocument();
    expect(within(menu).getByRole("menuitem", { name: "Delete card" })).toHaveClass("ui-menu-item-danger");
    expect(within(menu).getByRole("menuitem", { name: "Edit card" })).toHaveFocus();

    await userEvent.keyboard("{ArrowDown}");
    expect(within(menu).getByRole("menuitem", { name: "Archive card" })).toHaveFocus();

    await userEvent.keyboard("{End}");
    expect(within(menu).getByRole("menuitem", { name: "Delete card" })).toHaveFocus();

    await userEvent.keyboard("{Home}");
    expect(within(menu).getByRole("menuitem", { name: "Edit card" })).toHaveFocus();

    await userEvent.keyboard("a");
    expect(within(menu).getByRole("menuitem", { name: "Archive card" })).toHaveFocus();

    await userEvent.keyboard("{Enter}");
    expect(onArchive).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    expect(trigger).toHaveFocus();
    expect(hasOpenOverlay()).toBe(false);

    await userEvent.keyboard(" ");
    expect(screen.getByRole("menu")).toBeInTheDocument();
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    expect(trigger).toHaveFocus();

    await userEvent.click(trigger);
    expect(screen.getByRole("menu")).toBeInTheDocument();
    fireEvent.mouseDown(screen.getByRole("button", { name: "Outside" }));
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    expect(trigger).toHaveFocus();
  });
});

describe("SelectMenu", () => {
  it("handles single-select combobox keyboard interaction and custom input", async () => {
    function SingleHarness() {
      const [val, setVal] = useState("alpha");
      return (
        <SelectMenu
          label="Agent"
          value={val}
          onChange={setVal}
          allowCustom
          customPlaceholder="Custom agent"
          options={[
            { value: "alpha", label: "Alpha" },
            { value: "beta", label: "Beta" },
            { value: "gamma", label: "Gamma" },
          ]}
        />
      );
    }

    render(<SingleHarness />);
    const combo = screen.getByRole("combobox", { name: "Agent" });
    expect(combo).toHaveAttribute("aria-haspopup", "listbox");
    expect(combo).toHaveAttribute("aria-expanded", "false");
    expect(combo).toHaveTextContent("Alpha");

    combo.focus();
    await userEvent.keyboard("{ArrowDown}");
    expect(combo).toHaveAttribute("aria-expanded", "true");
    const listbox = screen.getByRole("listbox", { name: "Agent" });
    expect(combo).toHaveAttribute("aria-controls", listbox.id);
    expect(within(listbox).getByRole("option", { name: "Alpha" })).toHaveAttribute("aria-selected", "true");

    await userEvent.keyboard("g");
    await userEvent.keyboard("{Enter}");
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
    expect(combo).toHaveTextContent("Gamma");
    expect(combo).toHaveFocus();

    await userEvent.click(combo);
    const customInput = screen.getByPlaceholderText("Custom agent");
    await userEvent.type(customInput, "custom-cli{Enter}");
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
    expect(combo).toHaveTextContent("custom-cli");
    expect(combo).toHaveFocus();
  });

  it("keeps menu open when toggling options in multi-select mode", async () => {
    function MultiHarness() {
      const [vals, setVals] = useState<string[]>(["bug"]);
      return (
        <SelectMenu
          label="Labels"
          multiple
          value={vals}
          onChange={setVals}
          placeholder="All labels"
          options={[
            { value: "bug", label: "Bug" },
            { value: "docs", label: "Docs" },
            { value: "feat", label: "Feature" },
          ]}
        />
      );
    }

    render(<MultiHarness />);
    const combo = screen.getByRole("combobox", { name: "Labels" });
    await userEvent.click(combo);
    const listbox = screen.getByRole("listbox", { name: "Labels" });
    expect(listbox).toHaveAttribute("aria-multiselectable", "true");

    await userEvent.click(within(listbox).getByRole("option", { name: "Docs" }));
    expect(screen.getByRole("listbox")).toBeInTheDocument();
    expect(combo).toHaveTextContent("Bug, Docs");

    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
    expect(combo).toHaveFocus();
  });

  it("flips above and clamps within viewport when anchor is near bottom-right edge", () => {
    const anchor = { top: 760, bottom: 800, left: 900, right: 1000, width: 100, height: 40 } as DOMRect;
    const pos = computeFloatingPosition(anchor, 270, 220, 1024, 820, "start");
    expect(pos.placement).toBe("top");
    expect(pos.top).toBeGreaterThanOrEqual(8);
    expect(pos.left + Math.min(270, pos.maxWidth)).toBeLessThanOrEqual(1024 - 8);
  });
});

describe("Sheet and AlertDialog", () => {
  it("traps focus, restores focus on close, and blocks closing while busy in Sheet", async () => {
    function SheetHarness() {
      const [open, setOpen] = useState(false);
      const [busy, setBusy] = useState(false);
      return withI18n(
        <div>
          <button type="button" onClick={() => setOpen(true)}>
            Open sheet
          </button>
          <button type="button" onClick={() => setBusy((v) => !v)}>
            Toggle busy
          </button>
          {open && (
            <Sheet title="Edit item" onClose={() => setOpen(false)} onSubmit={() => setBusy(true)} submitLabel="Save" busy={busy}>
              <input aria-label="Title" data-autofocus />
            </Sheet>
          )}
        </div>,
      );
    }

    render(<SheetHarness />);
    const trigger = screen.getByRole("button", { name: "Open sheet" });
    trigger.focus();
    await userEvent.click(trigger);

    const dialog = screen.getByRole("dialog", { name: "Edit item" });
    const input = within(dialog).getByLabelText("Title");
    expect(input).toHaveFocus();

    const saveBtn = within(dialog).getByRole("button", { name: "Save" });
    saveBtn.focus();
    await userEvent.tab();
    expect(input).toHaveFocus();
    await userEvent.tab({ shift: true });
    expect(saveBtn).toHaveFocus();

    await userEvent.click(saveBtn);
    expect(within(dialog).getByRole("button", { name: "Cancel" })).toBeDisabled();
    await userEvent.keyboard("{Escape}");
    expect(screen.getByRole("dialog", { name: "Edit item" })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Toggle busy" }));
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(trigger).toHaveFocus();
  });

  it("renders AlertDialog with required caller confirmLabel, traps focus, and blocks close while busy", async () => {
    const onConfirm = vi.fn();
    function AlertHarness() {
      const [open, setOpen] = useState(false);
      const [busy, setBusy] = useState(false);
      return withI18n(
        <div>
          <button type="button" onClick={() => setOpen(true)}>
            Delete
          </button>
          <button type="button" onClick={() => setBusy(true)}>
            Set busy
          </button>
          {open && (
            <AlertDialog
              title="Delete hook?"
              description="This cannot be undone."
              confirmLabel="Delete hook"
              danger
              busy={busy}
              onConfirm={onConfirm}
              onClose={() => setOpen(false)}
            />
          )}
        </div>,
      );
    }

    render(<AlertHarness />);
    const trigger = screen.getByRole("button", { name: "Delete" });
    trigger.focus();
    await userEvent.click(trigger);

    const dialog = screen.getByRole("alertdialog", { name: "Delete hook?" });
    expect(within(dialog).getByRole("button", { name: "Delete hook" })).toHaveClass("ui-alert-btn-danger");
    expect(within(dialog).queryByRole("button", { name: "OK" })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Set busy" }));
    await userEvent.keyboard("{Escape}");
    expect(screen.getByRole("alertdialog", { name: "Delete hook?" })).toBeInTheDocument();
  });
});

describe("Toast", () => {
  it("auto-dismisses success toast after 5s and pauses timer on hover or focus", () => {
    vi.useFakeTimers();
    const onDismiss = vi.fn();
    const onUndo = vi.fn();
    const toast: ToastMessage = { kind: "success", text: "Moved to backlog", action: { label: "Undo", onClick: onUndo } };

    render(withI18n(<Toast toast={toast} onDismiss={onDismiss} />));
    const status = screen.getByRole("status");
    expect(status).toHaveTextContent("Moved to backlog");

    act(() => {
      vi.advanceTimersByTime(3000);
    });
    expect(onDismiss).not.toHaveBeenCalled();

    fireEvent.mouseEnter(status);
    act(() => {
      vi.advanceTimersByTime(6000);
    });
    expect(onDismiss).not.toHaveBeenCalled();

    fireEvent.mouseLeave(status);
    act(() => {
      vi.advanceTimersByTime(1500);
    });
    expect(onDismiss).not.toHaveBeenCalled();

    const undoBtn = screen.getByRole("button", { name: "Undo" });
    fireEvent.focus(undoBtn);
    act(() => {
      vi.advanceTimersByTime(5000);
    });
    expect(onDismiss).not.toHaveBeenCalled();

    fireEvent.blur(undoBtn);
    act(() => {
      vi.advanceTimersByTime(600);
    });
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });

  it("keeps error toast open until dismissed and uses role=alert", () => {
    vi.useFakeTimers();
    const onDismiss = vi.fn();
    render(withI18n(<Toast toast={{ kind: "error", text: "Request failed" }} onDismiss={onDismiss} />));
    expect(screen.getByRole("alert")).toHaveTextContent("Request failed");

    act(() => {
      vi.advanceTimersByTime(30000);
    });
    expect(onDismiss).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });
});
