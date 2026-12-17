import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { makeMeta } from "../test/fixtures";
import { defaultServer } from "../test/mocks";
import { renderApp } from "../test/render";

describe("theme", () => {
  it("applies the server default when nothing is stored", async () => {
    const server = defaultServer();
    server.on("GET", "/api/meta", { body: makeMeta("en", { theme_default: "dark" }) });
    await renderApp(server);
    expect(document.documentElement.dataset.theme).toBe("dark");
    expect(screen.getByRole("combobox", { name: "Theme" })).toHaveValue("dark");
  });

  it("switches light, dark and auto on html and persists the choice", async () => {
    await renderApp(defaultServer());
    const select = screen.getByRole("combobox", { name: "Theme" });
    expect(within(select).getAllByRole("option").map((option) => option.textContent)).toEqual(["Light", "Dark", "Auto"]);
    expect(document.documentElement.dataset.theme).toBe("auto");
    await userEvent.selectOptions(select, "dark");
    expect(document.documentElement.dataset.theme).toBe("dark");
    expect(window.localStorage.getItem("kander.web.theme")).toBe("dark");
    await userEvent.selectOptions(select, "light");
    expect(document.documentElement.dataset.theme).toBe("light");
    await userEvent.selectOptions(select, "auto");
    expect(document.documentElement.dataset.theme).toBe("auto");
    expect(window.localStorage.getItem("kander.web.theme")).toBe("auto");
  });

  it("prefers the stored theme over the server default", async () => {
    window.localStorage.setItem("kander.web.theme", "light");
    const server = defaultServer();
    server.on("GET", "/api/meta", { body: makeMeta("en", { theme_default: "dark" }) });
    await renderApp(server);
    expect(document.documentElement.dataset.theme).toBe("light");
  });

  it("ignores an invalid stored theme", async () => {
    window.localStorage.setItem("kander.web.theme", "neon");
    await renderApp(defaultServer());
    expect(document.documentElement.dataset.theme).toBe("auto");
  });
});

describe("language", () => {
  it("lists the supported languages with native names", async () => {
    await renderApp(defaultServer());
    const select = screen.getByRole("combobox", { name: "Language" });
    expect(within(select).getAllByRole("option").map((option) => option.textContent)).toEqual(["简体中文", "English", "日本語"]);
    expect(select).toHaveValue("en");
  });

  it("fetches the target bundle, re-renders in that language and remembers it", async () => {
    const server = defaultServer();
    await renderApp(server);
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "Language" }), "ja");
    expect(await screen.findByRole("group", { name: "ボード" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: /^バックログ/ })).toBeInTheDocument();
    expect(screen.getByRole("searchbox", { name: "タスクを検索" })).toBeInTheDocument();
    expect(server.callsTo("GET", "/api/meta").at(-1)?.search.get("lang")).toBe("ja");
    expect(window.localStorage.getItem("kander.web.lang")).toBe("ja");
    expect(document.documentElement.lang).toBe("ja");
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "言語" }), "cn");
    expect(await screen.findByRole("group", { name: "看板" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: /^待规划/ })).toBeInTheDocument();
    expect(document.documentElement.lang).toBe("zh-CN");
  });

  it("loads the stored language on startup with a second meta request", async () => {
    window.localStorage.setItem("kander.web.lang", "ja");
    const server = defaultServer();
    await renderApp(server, "", false);
    await screen.findByRole("group", { name: "ボード" });
    const metaCalls = server.callsTo("GET", "/api/meta");
    expect(metaCalls).toHaveLength(2);
    expect(metaCalls[0].search.has("lang")).toBe(false);
    expect(metaCalls[1].search.get("lang")).toBe("ja");
  });

  it("does not refetch meta when the stored language is already the server default", async () => {
    window.localStorage.setItem("kander.web.lang", "en");
    const server = defaultServer();
    await renderApp(server);
    expect(server.callsTo("GET", "/api/meta")).toHaveLength(1);
  });

  it("ignores a stored language the server does not support", async () => {
    window.localStorage.setItem("kander.web.lang", "fr");
    const server = defaultServer();
    await renderApp(server);
    expect(server.callsTo("GET", "/api/meta")).toHaveLength(1);
    expect(screen.getByRole("combobox", { name: "Language" })).toHaveValue("en");
  });

  it("keeps the current language and reports an error when the switch fails", async () => {
    const server = defaultServer();
    await renderApp(server);
    server.on("GET", "/api/meta", { status: 500, body: { error: { code: "internal", message: "meta down" } } });
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "Language" }), "ja");
    expect(await screen.findByRole("alert")).toHaveTextContent("Could not switch the language: meta down");
    expect(screen.getByRole("group", { name: "Board" })).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("combobox", { name: "Language" })).toHaveValue("en"));
    expect(window.localStorage.getItem("kander.web.lang")).toBeNull();
  });

  it("reloads the open card with the new lang query", async () => {
    const server = defaultServer();
    await renderApp(server, "#/task/20261215-alpha-task");
    await screen.findByText("Spec body text");
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "Language" }), "cn");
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
