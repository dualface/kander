import { render, screen } from "@testing-library/react";
import { App } from "../App";
import { installEventSource, type MockServer } from "./mocks";

export async function renderApp(server: MockServer, hash = "", awaitBoard = true) {
  server.install();
  installEventSource();
  window.location.hash = hash;
  const view = render(<App />);
  if (awaitBoard) {
    await screen.findByRole("group", { name: "Board" });
  }
  return view;
}
