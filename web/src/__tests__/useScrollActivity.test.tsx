import { act, render } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { SCROLL_HIDE_DELAY_MS, useScrollActivity } from "../hooks/useScrollActivity";

function Harness() {
  useScrollActivity();
  return (
    <div>
      <div data-testid="first" className="column-body" />
      <div data-testid="second" className="detail-body" />
    </div>
  );
}

describe("useScrollActivity", () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it("marks scrolling elements, extends the timer on repeated scrolls, clears after 800ms, and cleans up on unmount", () => {
    vi.useFakeTimers();
    const { getByTestId, unmount } = render(<Harness />);
    const first = getByTestId("first");
    const second = getByTestId("second");

    expect(SCROLL_HIDE_DELAY_MS).toBe(800);
    expect(first.hasAttribute("data-scrolling")).toBe(false);

    act(() => {
      first.dispatchEvent(new Event("scroll"));
    });
    expect(first.hasAttribute("data-scrolling")).toBe(true);
    expect(second.hasAttribute("data-scrolling")).toBe(false);

    act(() => {
      vi.advanceTimersByTime(500);
    });
    expect(first.hasAttribute("data-scrolling")).toBe(true);

    act(() => {
      first.dispatchEvent(new Event("scroll"));
      second.dispatchEvent(new Event("scroll"));
    });
    expect(first.hasAttribute("data-scrolling")).toBe(true);
    expect(second.hasAttribute("data-scrolling")).toBe(true);

    act(() => {
      vi.advanceTimersByTime(500);
    });
    expect(first.hasAttribute("data-scrolling")).toBe(true);
    expect(second.hasAttribute("data-scrolling")).toBe(true);

    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(first.hasAttribute("data-scrolling")).toBe(false);
    expect(second.hasAttribute("data-scrolling")).toBe(false);

    act(() => {
      document.dispatchEvent(new Event("scroll"));
    });

    act(() => {
      first.dispatchEvent(new Event("scroll"));
    });
    expect(first.hasAttribute("data-scrolling")).toBe(true);

    unmount();
    expect(first.hasAttribute("data-scrolling")).toBe(false);
    expect(vi.getTimerCount()).toBe(0);

    const orphan = document.createElement("div");
    document.body.appendChild(orphan);
    try {
      orphan.dispatchEvent(new Event("scroll"));
      expect(orphan.hasAttribute("data-scrolling")).toBe(false);
      expect(vi.getTimerCount()).toBe(0);
    } finally {
      orphan.remove();
    }
  });
});
