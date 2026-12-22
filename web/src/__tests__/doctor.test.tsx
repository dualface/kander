import { act, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { formatRawDoctorOutput, groupDoctorLines } from "../components/doctor/DoctorView";
import { CSRF_HEADER, defaultServer, FakeEventSource, failure } from "../test/mocks";
import { renderApp } from "../test/render";

describe("doctor view", () => {
  it("groups doctor lines with result action continuations cleanly and formats raw output in arrival order", () => {
    const lines = [
      { seq: 1, level: "ok", section: "services", text: "worker running" },
      { seq: 2, level: "warn", section: "agents", text: "codex not in PATH" },
      { seq: 3, level: "action", section: "result", text: "Tip: Run kander init in projects missing rules:" },
      { seq: 4, level: "info", section: "result", text: "  cd ~/repo && kander init" },
      { seq: 5, level: "info", section: "result", text: "" },
      { seq: 6, level: "error", section: "config", text: "missing token" },
      { seq: 7, level: "note", section: "header", text: "checked 4 items" },
    ];
    const groups = groupDoctorLines(lines);
    expect(groups.attention.map((l) => l.seq)).toEqual([2, 6]);
    expect(groups.actions.map((l) => l.seq)).toEqual([3, 4]);
    expect(groups.other.map((l) => l.seq)).toEqual([1, 5, 7]);
    expect(formatRawDoctorOutput(lines)).toContain("[OK] [services] worker running\n[WARN] [agents] codex not in PATH");
  });

  it("explains read-only checks before starting without auto-running, streams in arrival order, groups pending suggestions and commands under Suggested actions, and copies raw output", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });

    const server = defaultServer();
    server.on("POST", "/api/doctor/run", { body: { run_id: "run-42" } });

    await renderApp(server, "#/doctor", false);
    expect(await screen.findByRole("heading", { name: "Diagnostics" })).toBeInTheDocument();
    expect(screen.getByText("What it checks")).toBeInTheDocument();
    expect(screen.getByText("Read-only in Web UI")).toBeInTheDocument();
    expect(screen.getByText(/only inspects your setup and does not modify local files/i)).toBeInTheDocument();
    expect(server.callsTo("POST", "/api/doctor/run")).toHaveLength(0);

    await userEvent.click(screen.getByRole("button", { name: "Start diagnostics" }));
    const runCall = server.callsTo("POST", "/api/doctor/run")[0];
    expect(runCall.headers).toMatchObject(CSRF_HEADER);

    const stream = FakeEventSource.instances.find((es) => es.url === "/api/doctor/stream/run-42");
    expect(stream).toBeDefined();

    act(() => {
      stream?.emit("line", { seq: 1, level: "ok", section: "services", text: "worker running" });
      stream?.emit("line", { seq: 2, level: "warn", section: "agents", text: "codex not in PATH" });
      stream?.emit("line", { seq: 3, level: "action", section: "result", text: "Tip: Add Kander rules references with kander init" });
      stream?.emit("line", { seq: 4, level: "info", section: "result", text: "  cd ~/demo && kander init" });
    });

    const liveItems = document.querySelectorAll(".doctor-log li");
    expect(Array.from(liveItems).map((el) => el.textContent)).toEqual([
      expect.stringContaining("worker running"),
      expect.stringContaining("codex not in PATH"),
      expect.stringContaining("Add Kander rules references with kander init"),
      expect.stringContaining("cd ~/demo && kander init"),
    ]);
    expect(screen.getByRole("button", { name: "Stop" })).toBeInTheDocument();

    act(() => {
      stream?.emit("done", {
        healthy: true,
        canceled: false,
        summary: { lines: 4, ok: 1, warnings: 1, errors: 0, actions: 1, truncated: false, conclusion: "ready" },
      });
    });

    const attention = await screen.findByRole("region", { name: "Needs attention" });
    expect(within(attention).getByText("codex not in PATH")).toBeVisible();

    expect(screen.queryByRole("region", { name: "Handled" })).not.toBeInTheDocument();
    const actions = screen.getByRole("region", { name: "Suggested actions" });
    expect(within(actions).getByText("1")).toBeInTheDocument();
    expect(within(actions).getByText(/Add Kander rules references with kander init/)).toBeVisible();
    expect(within(actions).getByText(/cd ~\/demo && kander init/)).toBeVisible();

    const otherTrigger = screen.getByRole("button", { name: /Other/ });
    expect(otherTrigger).toHaveAttribute("aria-expanded", "false");
    expect(screen.getByText("worker running")).not.toBeVisible();
    await userEvent.click(otherTrigger);
    expect(otherTrigger).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByText("worker running")).toBeVisible();

    expect(document.querySelector('.doctor-level-ok [data-icon="check"]')).toHaveAttribute("aria-hidden", "true");
    expect(document.querySelector('.doctor-level-warn [data-icon="warning"]')).toHaveAttribute("aria-hidden", "true");
    expect(document.querySelector('.doctor-level-action [data-icon="arrow-right"]')).toHaveAttribute("aria-hidden", "true");
    expect(screen.getByText(/Healthy/)).toBeInTheDocument();
    expect(screen.getByText("1 OK · 1 warnings · 0 errors · 1 suggested actions")).toBeInTheDocument();
    expect(stream?.closed).toBe(true);

    const copyBtn = screen.getByRole("button", { name: "Copy raw output" });
    await userEvent.click(copyBtn);
    expect(writeText).toHaveBeenCalledWith(
      "[OK] [services] worker running\n[WARN] [agents] codex not in PATH\n[ACTION] [result] Tip: Add Kander rules references with kander init\n[INFO] [result]   cd ~/demo && kander init",
    );
    expect(copyBtn).toBeEnabled();
    expect(screen.getByText("Copied")).toBeInTheDocument();
  });

  it("stops an active run and handles stream errors and 409 doctor_running conflicts", async () => {
    const server = defaultServer();
    server.on("POST", "/api/doctor/run", { body: { run_id: "run-50" } });

    await renderApp(server, "#/doctor", false);
    await screen.findByRole("heading", { name: "Diagnostics" });
    await userEvent.click(screen.getByRole("button", { name: "Start diagnostics" }));

    const stream1 = FakeEventSource.instances.find((es) => es.url === "/api/doctor/stream/run-50");
    act(() => {
      stream1?.emit("line", { seq: 1, level: "warn", section: "agents", text: "partial warning" });
    });
    await userEvent.click(screen.getByRole("button", { name: "Stop" }));
    expect(stream1?.closed).toBe(true);
    expect(screen.getByText(/Diagnostic canceled/)).toBeInTheDocument();

    server.on("POST", "/api/doctor/run", { body: { run_id: "run-51" } });
    await userEvent.click(screen.getByRole("button", { name: "Start diagnostics" }));
    const stream2 = FakeEventSource.instances.find((es) => es.url === "/api/doctor/stream/run-51");
    act(() => {
      stream2?.emit("error");
    });
    expect(await screen.findByRole("alert")).toHaveTextContent(/disconnected before completion/i);

    server.on("POST", "/api/doctor/run", failure(409, "doctor_running", "doctor already active"));
    await userEvent.click(screen.getByRole("button", { name: "Start diagnostics" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/already in progress/i);
  });

  it("closes EventSource when unmounted while streaming", async () => {
    const server = defaultServer();
    server.on("POST", "/api/doctor/run", { body: { run_id: "run-99" } });

    const view = await renderApp(server, "#/doctor", false);
    await screen.findByRole("heading", { name: "Diagnostics" });
    await userEvent.click(screen.getByRole("button", { name: "Start diagnostics" }));

    const stream = FakeEventSource.instances.find((es) => es.url === "/api/doctor/stream/run-99");
    expect(stream?.closed).toBe(false);
    view.unmount();
    expect(stream?.closed).toBe(true);
  });
});
