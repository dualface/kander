import { act, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ALPHA, DELTA, PROJECT, makeBoard, makeMeta } from "../test/fixtures";
import { FakeEventSource, defaultServer } from "../test/mocks";
import { renderApp } from "../test/render";

const BOARD = `/api/projects/${PROJECT}/board`;
const TASK = new RegExp(`^/api/projects/${PROJECT}/tasks/[^/]+$`);

function frame(taskId: string | undefined, cursor: string) {
  return { cursor, events: [{ seq: 1, type: "task.moved", task_id: taskId, state: "todo", revision: 5 }], has_more: false };
}

async function waitForLatestStream(minCount = 1): Promise<FakeEventSource> {
  return waitFor(() => {
    expect(FakeEventSource.instances.length).toBeGreaterThanOrEqual(minCount);
    const stream = FakeEventSource.latest();
    expect(stream).toBeDefined();
    return stream;
  });
}

afterEach(() => {
  vi.useRealTimers();
});

describe("live updates", () => {
  it("opens the stream with the board cursor and reports connecting, live and reconnecting", async () => {
    await renderApp(defaultServer());
    const stream = await waitForLatestStream();
    expect(stream.url).toBe(`/api/projects/${PROJECT}/events?cursor=cursor-1`);
    expect(screen.getByRole("status", { name: "Live updates" })).toHaveTextContent("Connecting");
    act(() => stream.emit("open"));
    expect(screen.getByRole("status", { name: "Live updates" })).toHaveTextContent("Live");
    act(() => stream.emit("stream_error", { code: "unreachable", message: "server down" }));
    expect(screen.getByRole("status", { name: "Live updates" })).toHaveTextContent("Reconnecting…");
    act(() => stream.emit("events", frame("x", "cursor-2")));
    expect(screen.getByRole("status", { name: "Live updates" })).toHaveTextContent("Live");
  });

  it("refreshes the board once, after a 300 ms debounce, when events arrive", async () => {
    const server = defaultServer();
    await renderApp(server);
    const stream = await waitForLatestStream();
    const before = server.callsTo("GET", BOARD).length;
    server.on("GET", BOARD, { body: makeBoard([ALPHA, DELTA, { ...ALPHA, task_id: "20261215-fresh-task", title: "Fresh arrival" }]) });
    act(() => {
      stream.emit("events", frame("a", "cursor-2"));
      stream.emit("events", frame("b", "cursor-3"));
    });
    expect(server.callsTo("GET", BOARD)).toHaveLength(before);
    expect(await screen.findByText("Fresh arrival")).toBeInTheDocument();
    expect(server.callsTo("GET", BOARD)).toHaveLength(before + 1);
  });

  it("reconnects with exponential backoff using the last cursor", async () => {
    await renderApp(defaultServer());
    const first = await waitForLatestStream();
    act(() => first.emit("events", frame("x", "cursor-9")));
    vi.useFakeTimers();
    act(() => first.emit("error"));
    expect(first.closed).toBe(true);
    expect(screen.getByRole("status", { name: "Live updates" })).toHaveTextContent("Reconnecting…");
    const count = FakeEventSource.instances.length;
    act(() => {
      vi.advanceTimersByTime(999);
    });
    expect(FakeEventSource.instances).toHaveLength(count);
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(FakeEventSource.instances).toHaveLength(count + 1);
    const second = FakeEventSource.latest();
    expect(second.url).toBe(`/api/projects/${PROJECT}/events?cursor=cursor-9`);
    act(() => second.emit("error"));
    act(() => {
      vi.advanceTimersByTime(1999);
    });
    expect(FakeEventSource.instances).toHaveLength(count + 1);
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(FakeEventSource.instances).toHaveLength(count + 2);
    act(() => FakeEventSource.latest().emit("open"));
    vi.useRealTimers();
    expect(screen.getByRole("status", { name: "Live updates" })).toHaveTextContent("Live");
  });

  it("reloads the board and reconnects with the new cursor after a reset", async () => {
    const server = defaultServer();
    await renderApp(server);
    const stale = await waitForLatestStream();
    const before = server.callsTo("GET", BOARD).length;
    server.on("GET", BOARD, { body: makeBoard([ALPHA], { cursor: "cursor-fresh" }) });
    const instances = FakeEventSource.instances.length;
    act(() => stale.emit("reset"));
    expect(stale.closed).toBe(true);
    const fresh = await waitForLatestStream(instances + 1);
    expect(FakeEventSource.instances).toHaveLength(instances + 1);
    expect(fresh.url).toBe(`/api/projects/${PROJECT}/events?cursor=cursor-fresh`);
    expect(server.callsTo("GET", BOARD)).toHaveLength(before + 1);
    await waitFor(() => expect(screen.queryByText(DELTA.title)).not.toBeInTheDocument());
  });

  it("refreshes the open card only for events about that card", async () => {
    const server = defaultServer();
    await renderApp(server, `#/task/${ALPHA.task_id}`);
    await screen.findByText("Spec body text");
    const stream = await waitForLatestStream();
    const before = server.callsTo("GET", TASK).length;
    act(() => stream.emit("events", frame("someone-else", "cursor-2")));
    await waitFor(() => expect(server.callsTo("GET", BOARD).length).toBeGreaterThan(1));
    await new Promise((resolve) => setTimeout(resolve, 100));
    expect(server.callsTo("GET", TASK)).toHaveLength(before);
    act(() => stream.emit("events", frame(ALPHA.task_id, "cursor-3")));
    await waitFor(() => expect(server.callsTo("GET", TASK)).toHaveLength(before + 1));
  });

  it("does not open a stream when the server disables events", async () => {
    const server = defaultServer();
    server.on("GET", "/api/meta", { body: { ...makeMeta("en"), capabilities: { events: false } } });
    await renderApp(server);
    await act(async () => {});
    expect(FakeEventSource.instances).toHaveLength(0);
    expect(screen.queryByRole("status", { name: "Live updates" })).not.toBeInTheDocument();
  });

  it("closes the stream when the app unmounts", async () => {
    const view = await renderApp(defaultServer());
    const stream = await waitForLatestStream();
    view.unmount();
    expect(stream.closed).toBe(true);
  });
});
