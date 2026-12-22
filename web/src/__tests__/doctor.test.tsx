import { act, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { CSRF_HEADER, defaultServer, FakeEventSource, failure } from "../test/mocks";
import { renderApp } from "../test/render";

describe("doctor view", () => {
  it("starts a read-only doctor run, streams SSE lines and renders final summary", async () => {
    const server = defaultServer();
    server.on("POST", "/api/doctor/run", { body: { run_id: "run-42" } });

    await renderApp(server, "#/doctor", false);
    expect(await screen.findByText("Read-Only Doctor")).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Run Read-Only Doctor" }));
    const runCall = server.callsTo("POST", "/api/doctor/run")[0];
    expect(runCall.headers).toMatchObject(CSRF_HEADER);

    const stream = FakeEventSource.instances.find((es) => es.url === "/api/doctor/stream/run-42");
    expect(stream).toBeDefined();

    act(() => {
      stream?.emit("line", { seq: 1, level: "ok", section: "services", text: "worker running" });
      stream?.emit("line", { seq: 2, level: "warn", section: "agents", text: "codex not in PATH" });
      stream?.emit("line", { seq: 3, level: "action", section: "services", text: "Run kander service install worker" });
      stream?.emit("done", {
        healthy: true,
        canceled: false,
        summary: { lines: 3, ok: 1, warnings: 1, errors: 0, actions: 1, truncated: false, conclusion: "ready" },
      });
    });

    expect(await screen.findByText("worker running")).toBeInTheDocument();
    expect(screen.getByText("codex not in PATH")).toBeInTheDocument();
    expect(screen.getByText("Run kander service install worker")).toBeInTheDocument();
    expect(document.querySelector('.doctor-level-ok [data-icon="check"]')).toHaveAttribute("aria-hidden", "true");
    expect(document.querySelector('.doctor-level-warn [data-icon="warning"]')).toHaveAttribute("aria-hidden", "true");
    expect(document.querySelector('.doctor-level-action [data-icon="arrow-right"]')).toHaveAttribute("aria-hidden", "true");
    expect(screen.getByText("Healthy")).toBeInTheDocument();
    expect(screen.getByText("1 OK · 1 warnings · 0 errors · 1 actions")).toBeInTheDocument();
    expect(stream?.closed).toBe(true);
  });

  it("handles 409 doctor_running conflict cleanly", async () => {
    const server = defaultServer();
    server.on("POST", "/api/doctor/run", failure(409, "doctor_running", "doctor already active"));

    await renderApp(server, "#/doctor", false);
    await screen.findByText("Read-Only Doctor");
    await userEvent.click(screen.getByRole("button", { name: "Run Read-Only Doctor" }));

    expect(await screen.findByRole("alert")).toHaveTextContent(/already in progress/i);
  });

  it("closes EventSource when unmounted while streaming", async () => {
    const server = defaultServer();
    server.on("POST", "/api/doctor/run", { body: { run_id: "run-99" } });

    const view = await renderApp(server, "#/doctor", false);
    await screen.findByText("Read-Only Doctor");
    await userEvent.click(screen.getByRole("button", { name: "Run Read-Only Doctor" }));

    const stream = FakeEventSource.instances.find((es) => es.url === "/api/doctor/stream/run-99");
    expect(stream?.closed).toBe(false);
    view.unmount();
    expect(stream?.closed).toBe(true);
  });
});
