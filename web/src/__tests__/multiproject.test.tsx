import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { ACTIVE_CARDS, makeBoard, makeCard, makeDetail, makeFullOptionsCatalog, makeMeta, PROJECT } from "../test/fixtures";
import { defaultServer, FakeEventSource } from "../test/mocks";
import { renderApp } from "../test/render";
import { setViewportWidth } from "../test/viewport";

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
  it("switches to a read-only project from the sidebar list, loads its board and SSE stream, displays read-only banner, and disables write controls", async () => {
    const server = multiProjectServer();
    const user = userEvent.setup();
    await renderApp(server);

    const projectList = screen.getByRole("list", { name: "Projects" });
    const localProjectBtn = within(projectList).getByRole("button", { name: PROJECT });
    const otherProjectBtn = within(projectList).getByRole("button", { name: new RegExp(OTHER_PROJECT) });
    expect(localProjectBtn).toHaveAttribute("aria-current", "true");
    expect(within(otherProjectBtn).getByRole("img", { name: "Read-only" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "New chat" })).toBeEnabled();
    expect(screen.getByRole("button", { name: "Issues" })).toBeEnabled();

    await user.click(otherProjectBtn);

    expect(await screen.findByText("Remote readonly card")).toBeInTheDocument();
    expect(otherProjectBtn).toHaveAttribute("aria-current", "true");
    expect(screen.getByText(/Viewing “other-repo” in read-only mode/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "New chat" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Issues" })).toBeDisabled();

    await waitFor(() => {
      const stream = FakeEventSource.latest();
      expect(stream.url).toContain(`/api/projects/${OTHER_PROJECT}/events`);
      expect(stream.url).toContain("cursor=cursor-other-1");
    });

    await user.click(screen.getByText("Remote readonly card"));
    const detailPanel = await screen.findByRole("complementary", { name: "Task details" });
    expect(await within(detailPanel).findByRole("heading", { name: "Remote readonly card" })).toBeInTheDocument();
    expect(within(detailPanel).queryByRole("button", { name: "Start" })).not.toBeInTheDocument();
    await user.click(within(detailPanel).getByRole("button", { name: "More actions" }));
    const roMenu = screen.getByRole("menu", { name: "More actions" });
    expect(within(roMenu).getByRole("menuitem", { name: "Copy task ID" })).toBeInTheDocument();
    expect(within(roMenu).queryByRole("menuitem", { name: "Archive" })).not.toBeInTheDocument();
    expect(within(roMenu).queryByRole("menuitem", { name: "Move to Trash" })).not.toBeInTheDocument();
    await user.keyboard("{Escape}");

    await user.click(screen.getByRole("button", { name: "Settings" }));
    const projectTab = await screen.findByRole("tab", { name: "This project" });
    expect(projectTab).toBeDisabled();
    const globalTab = screen.getByRole("tab", { name: "Global default" });
    expect(globalTab).toHaveAttribute("aria-selected", "true");
  });

  it("shows read-only unavailable banner if navigated to #/issues while on a read-only project", async () => {
    const server = multiProjectServer();
    const user = userEvent.setup();
    await renderApp(server);

    const projectList = screen.getByRole("list", { name: "Projects" });
    await user.click(within(projectList).getByRole("button", { name: new RegExp(OTHER_PROJECT) }));
    await screen.findByText("Remote readonly card");

    act(() => {
      window.location.hash = "#/issues";
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });

    expect(await screen.findByText(/GitHub Issues are only available for the active local project/)).toBeInTheDocument();
    expect(server.callsTo("GET", `/api/projects/${OTHER_PROJECT}/issues`)).toHaveLength(0);
  });

  it("resets narrow column choice on direct project switch and after discarding unsaved settings changes", async () => {
    setViewportWidth(390);
    const otherDone = makeCard({ task_id: "20261217-remote-done-task", title: "Remote done card", state: "done", result: "completed", local: false });
    const server = multiProjectServer();
    server.on("GET", `/api/projects/${OTHER_PROJECT}/board`, {
      body: makeBoard([OTHER_CARD, otherDone], { project: OTHER_PROJECT, cursor: "cursor-other-1" }),
    });
    server.on("GET", "/api/options", (call) => ({
      body: makeFullOptionsCatalog((call.search.get("scope") as "project" | "global") ?? "project"),
    }));

    const user = userEvent.setup();
    const first = await renderApp(server);

    const chipsGroup = screen.getByRole("group", { name: "Board columns" });
    await user.click(within(chipsGroup).getByRole("button", { name: /^Done/ }));
    expect(screen.getByRole("region", { name: /^Done/ })).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Show sidebar" }));
    const drawer = screen.getByRole("dialog", { name: "Sidebar" });
    await user.click(within(drawer).getByRole("button", { name: new RegExp(OTHER_PROJECT) }));

    expect(await screen.findByRole("region", { name: /^To do/ })).toBeInTheDocument();
    expect(screen.getByText("Remote readonly card")).toBeInTheDocument();
    first.unmount();

    await renderApp(server);
    const chipsGroup2 = screen.getByRole("group", { name: "Board columns" });
    await user.click(within(chipsGroup2).getByRole("button", { name: /^Done/ }));
    expect(screen.getByRole("region", { name: /^Done/ })).toBeInTheDocument();

    setViewportWidth(1440);
    await user.click(await screen.findByRole("button", { name: "Settings" }));

    const combo = await screen.findByRole("combobox", { name: "CLI & terminal language" });
    await user.click(combo);
    const listbox = screen.getByRole("listbox", { name: "CLI & terminal language" });
    await user.click(within(listbox).getByRole("option", { name: "简体中文" }));

    const projectList = screen.getByRole("list", { name: "Projects" });
    await user.click(within(projectList).getByRole("button", { name: new RegExp(OTHER_PROJECT) }));

    const leaveDialog = await screen.findByRole("alertdialog", { name: "Unsaved changes" });
    await user.click(within(leaveDialog).getByRole("button", { name: "Discard changes" }));

    await user.click(screen.getByRole("button", { name: /^Board/ }));
    setViewportWidth(390);

    expect(await screen.findByRole("region", { name: /^To do/ })).toBeInTheDocument();
    expect(screen.getByText("Remote readonly card")).toBeInTheDocument();
  });
});
