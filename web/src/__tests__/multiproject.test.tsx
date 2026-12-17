import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { ACTIVE_CARDS, makeBoard, makeCard, makeDetail, makeMeta, PROJECT } from "../test/fixtures";
import { defaultServer, FakeEventSource } from "../test/mocks";
import { renderApp } from "../test/render";

const OTHER_PROJECT = "other-repo";
const OTHER_CARD = makeCard({ task_id: "20261217-remote-task", title: "Remote readonly card", state: "todo", local: false });

function multiProjectServer() {
  const server = defaultServer(ACTIVE_CARDS);
  server.on("GET", "/api/meta", (call) => ({
    body: makeMeta(call.search.get("lang") ?? "en", {
      projects: [
        { id: "p-1", name: PROJECT, is_local_cwd: true },
        { id: "p-2", name: OTHER_PROJECT, is_local_cwd: false },
      ],
    }),
  }));
  server.on("GET", `/api/projects/${OTHER_PROJECT}/board`, {
    body: makeBoard([OTHER_CARD], { project: OTHER_PROJECT, cursor: "cursor-other-1" }),
  });
  server.on("GET", `/api/projects/${OTHER_PROJECT}/tasks/${OTHER_CARD.task_id}`, {
    body: makeDetail(OTHER_CARD, { available_actions: [] }),
  });
  server.on("GET", `/api/projects/${OTHER_PROJECT}/events/history`, {
    body: { epoch: "e2", pruned_through_seq: 0, head_seq: 1, has_more: false, events: [] },
  });
  server.on("GET", "/api/options", (call) => ({
    body: {
      scope: call.search.get("scope") ?? "global",
      policy_backed: false,
      policy_revision: 0,
      policy: { bound: false, backed: false, revision: 0 },
      files: { global: "/home/user/.config/kander/config.json" },
      sections: [{ id: "interface", has_overrides: false, fields: [] }],
      warnings: [],
      ignored: [],
    },
  }));
  server.on("GET", "/api/workflow/flow", { body: { charts: [] } });
  return server;
}

describe("multi-project read-only switching", () => {
  it("switches to a read-only project, loads its board and SSE stream, displays read-only banner, and disables write controls", async () => {
    const server = multiProjectServer();
    const user = userEvent.setup();
    await renderApp(server);

    const projectSelect = screen.getByLabelText("Project");
    expect(projectSelect).toHaveValue("p-1");
    expect(screen.getByRole("button", { name: "Chat" })).toBeEnabled();
    expect(screen.getByRole("button", { name: "Issues" })).toBeEnabled();

    await user.selectOptions(projectSelect, "p-2");

    expect(await screen.findByText("Remote readonly card")).toBeInTheDocument();
    expect(screen.getByText(/Viewing “other-repo” in read-only mode/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Chat" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Issues" })).toBeDisabled();

    await waitFor(() => {
      const stream = FakeEventSource.latest();
      expect(stream.url).toContain(`/api/projects/${OTHER_PROJECT}/events`);
      expect(stream.url).toContain("cursor=cursor-other-1");
    });

    await user.click(screen.getByText("Remote readonly card"));
    expect(await screen.findByRole("heading", { name: "Remote readonly card" })).toBeInTheDocument();
    expect(screen.getByText("No available actions")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Options & Flow" }));
    const projectTab = await screen.findByRole("tab", { name: "Project" });
    expect(projectTab).toBeDisabled();
    const globalTab = screen.getByRole("tab", { name: "Global" });
    expect(globalTab).toHaveAttribute("aria-selected", "true");
  });

  it("shows read-only unavailable banner if navigated to #/issues while on a read-only project", async () => {
    const server = multiProjectServer();
    const user = userEvent.setup();
    await renderApp(server);

    await user.selectOptions(screen.getByLabelText("Project"), "p-2");
    await screen.findByText("Remote readonly card");

    act(() => {
      window.location.hash = "#/issues";
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });

    expect(await screen.findByText(/GitHub Issues are only available for the active local project/)).toBeInTheDocument();
    expect(server.callsTo("GET", `/api/projects/${OTHER_PROJECT}/issues`)).toHaveLength(0);
  });
});
