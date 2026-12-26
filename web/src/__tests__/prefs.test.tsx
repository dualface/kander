import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { makeMeta, PROJECT } from "../test/fixtures";
import { defaultServer, type MockServer } from "../test/mocks";
import { renderApp } from "../test/render";

function prefsServer(metaOverrides: Record<string, unknown> = {}): MockServer {
  const server = defaultServer();
  server.on("GET", "/api/meta", (call) => ({ body: makeMeta(call.search.get("lang") ?? "en", metaOverrides) }));
  server.on("GET", "/api/options", {
    body: {
      scope: "project",
      project: PROJECT,
      policy_backed: false,
      policy_revision: 0,
      policy: { bound: false, backed: false, revision: 0 },
      files: { global: "/g", project: "/p", project_exists: true },
      sections: [{ id: "interface", has_overrides: false, fields: [] }],
      warnings: [],
      ignored: [],
    },
  });
  server.on("GET", "/api/workflow/flow", { body: { charts: [] } });
  return server;
}

async function selectMenuOption(comboboxName: string, optionName: string) {
  const trigger = await screen.findByRole("combobox", { name: comboboxName });
  await userEvent.click(trigger);
  const listbox = screen.getByRole("listbox", { name: comboboxName });
  await userEvent.click(within(listbox).getByRole("option", { name: optionName }));
}

describe("theme", () => {
  it("applies the server default when nothing is stored and exposes it in Settings > Appearance & Language", async () => {
    const server = prefsServer({ theme_default: "dark" });
    await renderApp(server, "#/settings/general", false);
    expect(await screen.findByRole("heading", { name: "This browser" })).toBeInTheDocument();
    await waitFor(() => expect(document.documentElement.dataset.theme).toBe("dark"));
    expect(screen.getByRole("combobox", { name: "Theme" })).toHaveTextContent("Dark");
  });

  it("does not render theme or language pickers on the board header", async () => {
    await renderApp(prefsServer());
    expect(screen.queryByRole("combobox", { name: "Theme" })).not.toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: "Interface language" })).not.toBeInTheDocument();
  });

  it("switches light, dark and auto on html and persists the choice under kander.web.theme", async () => {
    await renderApp(prefsServer(), "#/settings/general", false);
    const trigger = await screen.findByRole("combobox", { name: "Theme" });
    expect(document.documentElement.dataset.theme).toBe("auto");
    await userEvent.click(trigger);
    const listbox = screen.getByRole("listbox", { name: "Theme" });
    expect(within(listbox).getAllByRole("option").map((option) => option.textContent)).toEqual(["Light", "Dark", "Auto"]);
    await userEvent.click(within(listbox).getByRole("option", { name: "Dark" }));
    expect(document.documentElement.dataset.theme).toBe("dark");
    expect(window.localStorage.getItem("kander.web.theme")).toBe("dark");
    await selectMenuOption("Theme", "Light");
    expect(document.documentElement.dataset.theme).toBe("light");
    await selectMenuOption("Theme", "Auto");
    expect(document.documentElement.dataset.theme).toBe("auto");
    expect(window.localStorage.getItem("kander.web.theme")).toBe("auto");
  });

  it("prefers the stored theme over the server default", async () => {
    window.localStorage.setItem("kander.web.theme", "light");
    const server = prefsServer({ theme_default: "dark" });
    await renderApp(server, "#/settings/general", false);
    await screen.findByRole("combobox", { name: "Theme" });
    expect(document.documentElement.dataset.theme).toBe("light");
  });

  it("ignores an invalid stored theme", async () => {
    window.localStorage.setItem("kander.web.theme", "neon");
    await renderApp(prefsServer(), "#/settings/general", false);
    await screen.findByRole("combobox", { name: "Theme" });
    expect(document.documentElement.dataset.theme).toBe("auto");
  });
});

describe("language", () => {
  it("lists the supported languages with native names in Settings > Appearance & Language", async () => {
    await renderApp(prefsServer(), "#/settings/general", false);
    const trigger = await screen.findByRole("combobox", { name: "Interface language" });
    expect(trigger).toHaveTextContent("English");
    await userEvent.click(trigger);
    const listbox = screen.getByRole("listbox", { name: "Interface language" });
    expect(within(listbox).getAllByRole("option").map((option) => option.textContent)).toEqual(["简体中文", "繁體中文", "English", "日本語", "한국어"]);
  });

  it("fetches the target bundle, re-renders in that language and remembers it under kander.web.lang", async () => {
    const server = prefsServer();
    await renderApp(server, "#/settings/general", false);
    await selectMenuOption("Interface language", "日本語");
    expect(await screen.findByRole("heading", { name: "このブラウザ" })).toBeInTheDocument();
    expect(server.callsTo("GET", "/api/meta").at(-1)?.search.get("lang")).toBe("ja");
    expect(window.localStorage.getItem("kander.web.lang")).toBe("ja");
    expect(document.documentElement.lang).toBe("ja");
    await userEvent.click(screen.getByRole("button", { name: "ボード" }));
    expect(await screen.findByRole("group", { name: "ボード" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: /^バックログ/ })).toBeInTheDocument();
    expect(screen.getByRole("searchbox", { name: "タスクを検索" })).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "設定" }));
    await selectMenuOption("表示言語", "繁體中文");
    expect(await screen.findByRole("heading", { name: "此瀏覽器" })).toBeInTheDocument();
    expect(server.callsTo("GET", "/api/meta").at(-1)?.search.get("lang")).toBe("tw");
    expect(window.localStorage.getItem("kander.web.lang")).toBe("tw");
    expect(document.documentElement.lang).toBe("zh-TW");
    await userEvent.click(screen.getByRole("button", { name: "看板" }));
    expect(await screen.findByRole("group", { name: "看板" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: /^待規劃/ })).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "設定" }));
    await selectMenuOption("介面語言", "한국어");
    expect(await screen.findByRole("heading", { name: "이 브라우저" })).toBeInTheDocument();
    expect(server.callsTo("GET", "/api/meta").at(-1)?.search.get("lang")).toBe("ko");
    expect(window.localStorage.getItem("kander.web.lang")).toBe("ko");
    expect(document.documentElement.lang).toBe("ko");
    await userEvent.click(screen.getByRole("button", { name: "보드" }));
    expect(await screen.findByRole("group", { name: "보드" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: /^백로그/ })).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "설정" }));
    await selectMenuOption("인터페이스 언어", "简体中文");
    expect(await screen.findByRole("heading", { name: "此浏览器" })).toBeInTheDocument();
    expect(document.documentElement.lang).toBe("zh-CN");
    await userEvent.click(screen.getByRole("button", { name: "看板" }));
    expect(await screen.findByRole("group", { name: "看板" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: /^待规划/ })).toBeInTheDocument();
  });

  it("loads the stored language on startup with a second meta request", async () => {
    window.localStorage.setItem("kander.web.lang", "ja");
    const server = prefsServer();
    await renderApp(server, "", false);
    await screen.findByRole("group", { name: "ボード" });
    const metaCalls = server.callsTo("GET", "/api/meta");
    expect(metaCalls).toHaveLength(2);
    expect(metaCalls[0].search.has("lang")).toBe(false);
    expect(metaCalls[1].search.get("lang")).toBe("ja");
  });

  it("does not refetch meta when the stored language is already the server default", async () => {
    window.localStorage.setItem("kander.web.lang", "en");
    const server = prefsServer();
    await renderApp(server);
    expect(server.callsTo("GET", "/api/meta")).toHaveLength(1);
  });

  it("ignores a stored language the server does not support", async () => {
    window.localStorage.setItem("kander.web.lang", "fr");
    const server = prefsServer();
    await renderApp(server, "#/settings/general", false);
    expect(await screen.findByRole("combobox", { name: "Interface language" })).toHaveTextContent("English");
    expect(server.callsTo("GET", "/api/meta")).toHaveLength(1);
  });

  it("keeps the current language and reports an error when the switch fails", async () => {
    const server = prefsServer();
    await renderApp(server, "#/settings/general", false);
    await screen.findByRole("combobox", { name: "Interface language" });
    server.on("GET", "/api/meta", { status: 500, body: { error: { code: "internal", message: "meta down" } } });
    await selectMenuOption("Interface language", "日本語");
    expect(await screen.findByRole("alert")).toHaveTextContent("Could not switch the language: meta down");
    await waitFor(() => expect(screen.getByRole("combobox", { name: "Interface language" })).toHaveTextContent("English"));
    expect(window.localStorage.getItem("kander.web.lang")).toBeNull();
  });

  it("reloads an opened task card with the new lang query after switching language", async () => {
    const server = prefsServer();
    await renderApp(server, "#/settings/general", false);
    await selectMenuOption("Interface language", "简体中文");
    await screen.findByRole("heading", { name: "此浏览器" });
    act(() => {
      window.location.hash = "#/task/20261215-alpha-task";
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    await screen.findByText("Spec body text");
    await waitFor(() => expect(server.callsTo("GET", "/api/projects/kander/tasks/20261215-alpha-task").at(-1)?.search.get("lang")).toBe("cn"));
  });
});

describe("bootstrap", () => {
  it("shows a load error when meta cannot be fetched", async () => {
    const server = defaultServer();
    server.on("GET", "/api/meta", { status: 500, body: { error: { code: "internal", message: "no meta" } } });
    await renderApp(server, "", false);
    expect(await screen.findByText("Could not load Kander: no meta")).toBeInTheDocument();
  });

  it("shows the restart notice when meta answers 401", async () => {
    const server = defaultServer();
    server.on("GET", "/api/meta", { status: 401, body: { error: { code: "unauthorized", message: "no session" } } });
    await renderApp(server, "", false);
    expect(await screen.findByText("The session ended. Restart kander web and open the new URL.")).toBeInTheDocument();
  });
});
