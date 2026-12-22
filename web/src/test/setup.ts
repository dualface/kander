import "@testing-library/jest-dom/vitest";
import { cleanup } from "@testing-library/react";
import { afterEach, beforeEach } from "vitest";
import { installMatchMediaMock, resetViewportWidth } from "./viewport";

installMatchMediaMock();

beforeEach(() => {
  installMatchMediaMock();
});

afterEach(() => {
  cleanup();
  resetViewportWidth();
  window.localStorage.clear();
  window.location.hash = "";
  document.documentElement.dataset.theme = "auto";
});
