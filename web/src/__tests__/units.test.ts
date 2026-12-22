import { describe, expect, it, vi } from "vitest";
import { ApiClient, ApiError, documentPath } from "../api";
import { cardsByState, columnStates } from "../components/boardModel";
import { format, formatTime, isBlank } from "../format";
import { parseRoute, parseTaskHash, settingsHash, taskHash } from "../hooks/useHashRoute";
import { mergeEvents } from "../hooks/useTimeline";
import { asTheme } from "../theme";
import { ALPHA, BETA, DELTA, GAMMA } from "../test/fixtures";

describe("format", () => {
  it("replaces Go template placeholders and drops missing ones", () => {
    expect(format("{{.V0}} moved to {{.V1}}", ["a", "b"])).toBe("a moved to b");
    expect(format("{{.V1}} before {{.V0}}", ["x", 2])).toBe("2 before x");
    expect(format("only {{.V0}} and {{.V3}}", ["x"])).toBe("only x and ");
    expect(format("no placeholders", ["x"])).toBe("no placeholders");
  });

  it("formats times and keeps unparseable values", () => {
    expect(formatTime("", "en")).toBe("");
    expect(formatTime("not a time", "en")).toBe("not a time");
    expect(formatTime("2026-12-15T10:24:00Z", "en")).toMatch(/2026/);
  });

  it("detects blank values", () => {
    expect(isBlank("  \n\t")).toBe(true);
    expect(isBlank(" x ")).toBe(false);
  });
});

describe("board model", () => {
  it("lists archive columns only when asked", () => {
    expect(columnStates(false)).toEqual(["backlog", "todo", "working", "handed_off", "review", "done"]);
    expect(columnStates(true)).toEqual(["backlog", "todo", "working", "handed_off", "review", "done", "archived", "trash"]);
  });

  it("buckets cards by state in server order", () => {
    const buckets = cardsByState([BETA, ALPHA, GAMMA, DELTA]);
    expect(buckets.get("todo")?.map((card) => card.task_id)).toEqual([BETA.task_id, GAMMA.task_id]);
    expect(buckets.get("backlog")).toEqual([ALPHA]);
    expect(buckets.get("done")).toBeUndefined();
  });

});

describe("hash route", () => {
  it("parses and builds task hashes", () => {
    expect(parseTaskHash("#/task/20261215-alpha-task")).toBe("20261215-alpha-task");
    expect(parseTaskHash(taskHash("a b/c"))).toBe("a b/c");
    expect(parseTaskHash("#/")).toBeNull();
    expect(parseTaskHash("#/task/")).toBeNull();
    expect(parseTaskHash("#/task/%E0%A4%A")).toBeNull();
    expect(parseTaskHash("")).toBeNull();
  });

  it("parses settings sections, falls back unknown sections to general, and maps legacy routes", () => {
    expect(settingsHash()).toBe("#/settings");
    expect(settingsHash("review")).toBe("#/settings/review");
    expect(parseRoute("#/settings")).toMatchObject({ view: "settings", settingsSection: "general", hasExplicitSettingsSection: false, canonicalHash: null });
    expect(parseRoute("#/settings/doctor")).toMatchObject({ view: "settings", settingsSection: "doctor", hasExplicitSettingsSection: true, canonicalHash: null });
    expect(parseRoute("#/settings/nope")).toMatchObject({ view: "settings", settingsSection: "general", hasExplicitSettingsSection: true, canonicalHash: null });
    expect(parseRoute("#/options")).toMatchObject({ view: "settings", settingsSection: "general", canonicalHash: "#/settings/general" });
    expect(parseRoute("#/agents")).toMatchObject({ view: "settings", settingsSection: "agents", canonicalHash: "#/settings/agents" });
    expect(parseRoute("#/hooks")).toMatchObject({ view: "settings", settingsSection: "hooks", canonicalHash: "#/settings/hooks" });
    expect(parseRoute("#/doctor")).toMatchObject({ view: "settings", settingsSection: "doctor", canonicalHash: "#/settings/doctor" });
  });
});

describe("timeline merge", () => {
  it("dedupes by seq and sorts newest first", () => {
    const merged = mergeEvents([{ seq: 5, type: "a" }, { seq: 3, type: "b" }], [{ seq: 7, type: "c" }, { seq: 5, type: "a2" }]);
    expect(merged.map((event) => `${event.seq}:${event.type}`)).toEqual(["7:c", "5:a2", "3:b"]);
  });
});

describe("theme values", () => {
  it("accepts only known themes", () => {
    expect(asTheme("dark")).toBe("dark");
    expect(asTheme("auto")).toBe("auto");
    expect(asTheme("x")).toBeNull();
    expect(asTheme(undefined)).toBeNull();
  });
});

describe("api client", () => {
  it("encodes document paths per segment", () => {
    expect(documentPath("source/github issue.json")).toBe("source/github%20issue.json");
  });

  it("sends the CSRF header and a JSON body on writes only", async () => {
    const fetcher = vi.fn(async () => new Response("{}", { status: 200 }));
    vi.stubGlobal("fetch", fetcher);
    const api = new ApiClient();
    api.csrf = "tok";
    await api.request("GET", "/api/meta");
    await api.request("POST", "/api/x", { a: 1 });
    const [, get] = fetcher.mock.calls[0] as unknown as [string, RequestInit];
    const [, post] = fetcher.mock.calls[1] as unknown as [string, RequestInit];
    expect(get.headers).not.toHaveProperty("X-Kander-CSRF");
    expect(get.body).toBeUndefined();
    expect(get.credentials).toBe("same-origin");
    expect(post.headers).toMatchObject({ "X-Kander-CSRF": "tok", "Content-Type": "application/json" });
    expect(post.body).toBe('{"a":1}');
  });

  it("turns error payloads into ApiError and notifies on 401", async () => {
    vi.stubGlobal("fetch", async () => new Response(JSON.stringify({ error: { code: "unauthorized", message: "gone" } }), { status: 401 }));
    const api = new ApiClient();
    const lost = vi.fn();
    api.onUnauthorized = lost;
    const failure = await api.request("GET", "/api/meta").catch((error: unknown) => error);
    expect(failure).toBeInstanceOf(ApiError);
    expect(failure).toMatchObject({ status: 401, code: "unauthorized", message: "gone" });
    expect(lost).toHaveBeenCalledTimes(1);
  });

  it("falls back to the HTTP status when the error body is not JSON", async () => {
    vi.stubGlobal("fetch", async () => new Response("<html>", { status: 502 }));
    const failure = await new ApiClient().request("GET", "/api/meta").catch((error: unknown) => error);
    expect(failure).toMatchObject({ status: 502, code: "http_error", message: "HTTP 502" });
  });

  it("wraps network failures", async () => {
    vi.stubGlobal("fetch", async () => {
      throw new TypeError("offline");
    });
    const failure = await new ApiClient().request("GET", "/api/meta").catch((error: unknown) => error);
    expect(failure).toMatchObject({ status: 0, code: "network", message: "offline" });
  });

  it("omits empty query values", () => {
    const api = new ApiClient();
    expect(api.eventsUrl("kander", "")).toBe("/api/projects/kander/events");
    expect(api.eventsUrl("kan der", "c 1")).toBe("/api/projects/kan%20der/events?cursor=c+1");
  });
});
