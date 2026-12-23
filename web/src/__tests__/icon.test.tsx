import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { Icon, ICON_NAMES, type IconName } from "../ui/Icon";

const REQUIRED_ICONS: IconName[] = [
  "grid",
  "activity",
  "board",
  "issue",
  "settings",
  "keyboard",
  "plus",
  "close",
  "back",
  "more",
  "search",
  "sidebar",
  "folder",
  "lock",
  "copy",
  "external",
  "check",
  "clock",
  "question",
  "warning",
  "error",
  "spinner",
  "chevrons-up-down",
  "arrow-right",
  "refresh",
  "archive",
  "trash",
  "play",
  "chat",
  "window",
];

describe("Icon", () => {
  it("provides every required icon with linear SVG attributes", () => {
    for (const name of REQUIRED_ICONS) {
      expect(ICON_NAMES).toContain(name);
      const { container, unmount } = render(<Icon name={name} />);
      const svg = container.querySelector("svg");
      expect(svg, name).not.toBeNull();
      expect(svg).toHaveAttribute("viewBox", "0 0 24 24");
      expect(svg).toHaveAttribute("fill", "none");
      expect(svg).toHaveAttribute("stroke", "currentColor");
      expect(svg).toHaveAttribute("stroke-width", "1.8");
      expect(svg).toHaveAttribute("stroke-linecap", "round");
      expect(svg).toHaveAttribute("stroke-linejoin", "round");
      expect(svg).toHaveAttribute("aria-hidden", "true");
      expect(svg).toHaveAttribute("data-icon", name);
      unmount();
    }
  });

  it("exposes role=img and aria-label when label is passed", () => {
    render(<Icon name="settings" label="Settings" size={20} />);
    const icon = screen.getByRole("img", { name: "Settings" });
    expect(icon).toHaveAttribute("width", "20");
    expect(icon).toHaveAttribute("height", "20");
    expect(icon).not.toHaveAttribute("aria-hidden");
  });

  it("applies spin class to spinner by default and respects spin prop", () => {
    const { container, rerender } = render(<Icon name="spinner" />);
    expect(container.querySelector("svg")).toHaveClass("icon", "icon-spin");
    rerender(<Icon name="spinner" spin={false} />);
    expect(container.querySelector("svg")).not.toHaveClass("icon-spin");
    rerender(<Icon name="refresh" spin />);
    expect(container.querySelector("svg")).toHaveClass("icon", "icon-spin");
  });
});
