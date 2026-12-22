import { spawnSync } from "node:child_process";
import { mkdtempSync, readdirSync, readFileSync, rmSync, statSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, extname, join, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const webDir = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const committed = resolve(webDir, "..", "internal", "web", "dist");
const viteBin = resolve(webDir, "node_modules", "vite", "bin", "vite.js");
const binaryExtensions = new Set([".woff2", ".woff", ".png", ".ico"]);

function listFiles(root) {
  const found = [];
  const walk = (dir) => {
    for (const entry of readdirSync(dir).sort()) {
      const full = join(dir, entry);
      if (statSync(full).isDirectory()) {
        walk(full);
      } else {
        found.push(relative(root, full).split("\\").join("/"));
      }
    }
  };
  walk(root);
  return found;
}

function compare(temp) {
  const build = spawnSync(process.execPath, [viteBin, "build", "--outDir", temp, "--emptyOutDir"], { cwd: webDir, encoding: "utf8" });
  if (build.status !== 0) {
    return ["vite build failed", build.stdout, build.stderr].filter(Boolean);
  }
  let existing;
  try {
    existing = listFiles(committed);
  } catch (error) {
    return [`cannot read ${committed}: ${error.message}`];
  }
  const fresh = listFiles(temp);
  const problems = [];
  for (const name of fresh.filter((item) => !existing.includes(item))) {
    problems.push(`missing from internal/web/dist: ${name}`);
  }
  for (const name of existing.filter((item) => !fresh.includes(item))) {
    problems.push(`unexpected in internal/web/dist: ${name}`);
  }
  for (const name of fresh.filter((item) => existing.includes(item))) {
    const left = readFileSync(join(temp, name));
    const right = readFileSync(join(committed, name));
    if (!left.equals(right)) {
      problems.push(`content differs: ${name}`);
    }
    if (!binaryExtensions.has(extname(name).toLowerCase()) && left.includes(13)) {
      problems.push(`CR byte in build output: ${name}`);
    }
  }
  if (problems.length === 0) {
    process.stdout.write(`check:dist ok: ${fresh.length} files match internal/web/dist\n`);
  }
  return problems;
}

const temp = mkdtempSync(join(tmpdir(), "kander-web-dist-"));
let problems;
try {
  problems = compare(temp);
} finally {
  rmSync(temp, { recursive: true, force: true });
}
if (problems.length > 0) {
  process.stderr.write(`check:dist failed\n${problems.map((line) => `  ${line}`).join("\n")}\n`);
  process.stderr.write("Run `npm run build` in web/ and commit internal/web/dist/.\n");
  process.exit(1);
}
