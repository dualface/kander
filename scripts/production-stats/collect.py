#!/usr/bin/env python3
import argparse
import contextlib
import datetime
import glob
import json
import os
import pathlib
import re
import shutil
import sqlite3
import sys
import tempfile

DESCRIPTION = (
    "Collect read-only facts from the done cards of one or more Kander boards.\n\n"
    "Usage:\n"
    "    python3 -I collect.py --out board.json [--cutoff YYYYMMDD] NAME=PROJECT_ROOT...\n"
    "    python3 -I collect.py --out board.json [--cutoff YYYYMMDD] --server [DATA_DIR] [--project NAME]...\n\n"
    "v1 boards: each PROJECT_ROOT must contain kanban/done/.\n\n"
    "v2 boards: --server reads the data directory of a kander server (default\n"
    "~/.local/share/kander-server). It finds every project in projects.json and\n"
    "reads projects/<name>-<id>/project.sqlite read-only (falling back to\n"
    "projects/<name>-<id>/board/done/); --project keeps only the named projects.\n"
    "It reads the files directly and never calls the server, so it can run while\n"
    "the server runs.\n\n"
    "The output JSON holds, per project, the cards, review runs (deduplicated by\n"
    "run ID), review batches (deduplicated by batch ID), and the latest disposition\n"
    "record of each finding."
)

KEYS = {
    "OWNER": "owner", "负责人": "owner",
    "SESSION": "session", "会话": "session",
    "STARTED_AT": "started", "开始时间": "started",
    "FINISHED_AT": "finished", "完成时间": "finished",
    "SIZE": "size", "TYPE": "type", "类型": "type",
    "MODELS": "models",
}
DEFAULT_SERVER = os.path.join(os.path.expanduser("~"), ".local", "share", "kander-server")
AGENTS = ["claude", "codex", "grok", "cursor", "pi", "devin", "opencode", "kimi", "droid", "agy"]
HEADER = re.compile(r"^- ([^:\s][^:]*?):\s*(.*)$")
FINDINGS = re.compile(r"```kander-findings\s*\n(.*?)\n```", re.S)
TIME = re.compile(r"(\d{4}-\d{2}-\d{2}) (\d{2}:\d{2})")
SIDECAR_RE = re.compile(r"^reviews/([^/]+)/sidecar\.json$")
DISP_RE = re.compile(r"^reviews/([^/]+)/dispositions/([^/]+)\.json$")
BATCH_DISP_RE = re.compile(r"^reviews/batches/([^/]+)/disposition\.json$")


def decode_text(raw):
    if isinstance(raw, bytes):
        return raw.decode("utf-8", errors="replace")
    return raw


def parse_header_text(text):
    header = {}
    for i, line in enumerate(text.splitlines()):
        if i > 60 or (line.startswith("## ") and header):
            break
        m = HEADER.match(line.rstrip("\r\n"))
        if m and m.group(1) in KEYS and KEYS[m.group(1)] not in header:
            header[KEYS[m.group(1)]] = m.group(2).strip()
    return header


def parse_header(path):
    with open(path, encoding="utf-8", errors="replace") as f:
        return parse_header_text(f.read())


def normalize_owner(value):
    value = (value or "").lower()
    for agent in AGENTS:
        if re.search(r"\b" + agent + r"\b", value):
            return agent
    return value or "unknown"


def parse_time(value):
    m = TIME.match(value or "")
    if not m:
        return None
    return datetime.datetime.strptime(m.group(1) + " " + m.group(2), "%Y-%m-%d %H:%M")


def parse_json_text(raw):
    try:
        return json.loads(decode_text(raw))
    except (TypeError, ValueError):
        return None


def load_json(path):
    try:
        with open(path, encoding="utf-8") as f:
            return json.load(f)
    except (OSError, ValueError):
        return None


def parse_findings_text(text):
    blocks = FINDINGS.findall(text)
    if not blocks:
        return None
    try:
        data = json.loads(blocks[-1])
    except ValueError:
        return None
    must = data.get("FINDINGS") or []
    nonblocking = data.get("NON_BLOCKING") or []
    return {
        "must": [x.get("id") for x in must],
        "nonblocking": [x.get("id") for x in nonblocking],
        "tiers": {x.get("id"): x.get("tier") for x in must + nonblocking},
    }


def parse_findings(report):
    try:
        with open(report, encoding="utf-8", errors="replace") as f:
            return parse_findings_text(f.read())
    except OSError:
        return None


def record_card(cards, task_id, h, has_plan):
    started, finished = parse_time(h.get("started")), parse_time(h.get("finished"))
    session = (h.get("session") or "").split()
    cards[task_id] = {
        "date": task_id[:8], "owner": normalize_owner(h.get("owner")),
        "size": (h.get("size") or "").lower(),
        "session_agent": session[0] if session else "",
        "session_id": session[1] if len(session) > 1 else "",
        "has_plan": has_plan,
        "models": h.get("models") or "",
        "minutes": (finished - started).total_seconds() / 60 if started and finished and finished >= started else None,
    }


def merge_disposition(dispositions, run_id, r):
    if not r:
        return
    key = "|".join([r.get("run_id") or run_id, r.get("finding_id") or "", r.get("task_id") or ""])
    old = dispositions.get(key)
    if old is None or (r.get("recorded_at") or "") > (old.get("recorded_at") or ""):
        dispositions[key] = {k: r.get(k) for k in ("run_id", "finding_id", "task_id", "status", "recorded_at")}


def collect_card_reviews(path, runs, batches, dispositions):
    reviews = os.path.join(path, "reviews")
    for sidecar in sorted(glob.glob(os.path.join(reviews, "*", "sidecar.json"))):
        d = load_json(sidecar)
        if not d or not d.get("run_id"):
            continue
        run_id = d["run_id"]
        run_dir = os.path.dirname(sidecar)
        if run_id not in runs:
            assignment = load_json(os.path.join(run_dir, "assignment.json")) or {}
            runs[run_id] = {
                "batch": d.get("batch_id"), "role": d.get("role"), "reviewer": d.get("reviewer"),
                "model": d.get("model") or "", "effort": d.get("effort") or "",
                "commit": d.get("commit"), "task_ids": d.get("task_ids") or [],
                "execution_status": d.get("execution_status"), "created": d.get("created_at"),
                "findings": parse_findings(os.path.join(run_dir, "report.md")),
                "items": assignment.get("items") or {},
            }
        for record_path in sorted(glob.glob(os.path.join(run_dir, "dispositions", "*.json"))):
            merge_disposition(dispositions, run_id, load_json(record_path))
    for batch_path in sorted(glob.glob(os.path.join(reviews, "batches", "*", "disposition.json"))):
        d = load_json(batch_path)
        if d is None:
            continue
        batch = d.get("batch") or {}
        batch_id = batch.get("batch_id") or os.path.basename(os.path.dirname(batch_path))
        batches.setdefault(batch_id, {"task_ids": batch.get("task_ids") or []})


def collect_card_reviews_docs(docs, runs, batches, dispositions):
    sidecars = []
    batch_disps = []
    disps_by_run = {}
    for p in sorted(docs):
        m = SIDECAR_RE.match(p)
        if m:
            sidecars.append((p, m.group(1)))
            continue
        m = DISP_RE.match(p)
        if m:
            disps_by_run.setdefault(m.group(1), []).append(p)
            continue
        m = BATCH_DISP_RE.match(p)
        if m:
            batch_disps.append((p, m.group(1)))
    for sidecar_path, run_dir_name in sidecars:
        d = parse_json_text(docs[sidecar_path])
        if not d or not d.get("run_id"):
            continue
        run_id = d["run_id"]
        if run_id not in runs:
            assign_raw = docs.get("reviews/" + run_dir_name + "/assignment.json")
            assignment = (parse_json_text(assign_raw) if assign_raw is not None else None) or {}
            report_raw = docs.get("reviews/" + run_dir_name + "/report.md")
            findings = parse_findings_text(decode_text(report_raw)) if report_raw is not None else None
            runs[run_id] = {
                "batch": d.get("batch_id"), "role": d.get("role"), "reviewer": d.get("reviewer"),
                "model": d.get("model") or "", "effort": d.get("effort") or "",
                "commit": d.get("commit"), "task_ids": d.get("task_ids") or [],
                "execution_status": d.get("execution_status"), "created": d.get("created_at"),
                "findings": findings,
                "items": assignment.get("items") or {},
            }
        for disp_path in disps_by_run.get(run_dir_name, []):
            merge_disposition(dispositions, run_id, parse_json_text(docs[disp_path]))
    for batch_path, batch_dir_name in batch_disps:
        d = parse_json_text(docs[batch_path])
        if d is None:
            continue
        batch = d.get("batch") or {}
        batch_id = batch.get("batch_id") or batch_dir_name
        batches.setdefault(batch_id, {"task_ids": batch.get("task_ids") or []})


def collect_project_dir(done, cutoff):
    cards, runs, batches, dispositions = {}, {}, {}, {}
    for name in sorted(os.listdir(done)):
        if not re.match(r"\d{8}", name) or name[:8] > cutoff:
            continue
        path = os.path.join(done, name)
        spec = os.path.join(path, "spec.md") if os.path.isdir(path) else path
        if not os.path.isfile(spec):
            continue
        task_id = name[:-3] if name.endswith(".md") else name
        h = parse_header(spec)
        record_card(cards, task_id, h, os.path.isfile(os.path.join(path, "reviews", "plan.json")))
        if os.path.isdir(path):
            collect_card_reviews(path, runs, batches, dispositions)
    return {"cards": cards, "runs": runs, "batches": batches, "dispositions": list(dispositions.values())}


def sqlite_file_stamp(db_path):
    stamps = []
    for suffix in ("", "-wal", "-journal"):
        p = db_path + suffix
        try:
            st = os.stat(p)
            stamps.append((suffix, True, st.st_size, st.st_mtime_ns))
        except FileNotFoundError:
            stamps.append((suffix, False, 0, 0))
    return tuple(stamps)


@contextlib.contextmanager
def open_sqlite_snapshot(db_path):
    if not os.path.exists(db_path + "-wal") and not os.path.exists(db_path + "-journal"):
        uri = pathlib.Path(db_path).resolve().as_uri() + "?mode=ro&immutable=1"
        conn = sqlite3.connect(uri, uri=True)
        try:
            yield conn
        finally:
            conn.close()
        return
    with tempfile.TemporaryDirectory(prefix="kander-stats-snap-") as tmp_dir:
        tmp_db = os.path.join(tmp_dir, "project.sqlite")
        stable = False
        for _ in range(6):
            pre = sqlite_file_stamp(db_path)
            for suffix in ("", "-wal", "-journal", "-shm"):
                dst = tmp_db + suffix
                if os.path.exists(dst):
                    os.remove(dst)
            shutil.copyfile(db_path, tmp_db)
            for suffix in ("-wal", "-journal"):
                src = db_path + suffix
                if os.path.exists(src):
                    shutil.copyfile(src, tmp_db + suffix)
            if sqlite_file_stamp(db_path) == pre:
                stable = True
                break
        if not stable:
            raise RuntimeError("sqlite database changed continuously during snapshot copy: " + db_path)
        conn = sqlite3.connect(tmp_db)
        try:
            yield conn
        finally:
            conn.close()


def collect_project_sqlite(db_path, cutoff):
    cards, runs, batches, dispositions = {}, {}, {}, {}
    with open_sqlite_snapshot(db_path) as conn:
        cur = conn.cursor()
        task_rows = cur.execute("SELECT task_id FROM tasks WHERE state = 'done' ORDER BY task_id").fetchall()
        for (task_id,) in task_rows:
            if not re.match(r"\d{8}", task_id) or task_id[:8] > cutoff:
                continue
            doc_rows = cur.execute("SELECT path, content FROM task_documents WHERE task_id = ? ORDER BY path", (task_id,)).fetchall()
            docs = {p: c for p, c in doc_rows}
            spec_raw = docs.get("spec.md")
            if spec_raw is None:
                continue
            h = parse_header_text(decode_text(spec_raw))
            record_card(cards, task_id, h, "reviews/plan.json" in docs)
            collect_card_reviews_docs(docs, runs, batches, dispositions)
    return {"cards": cards, "runs": runs, "batches": batches, "dispositions": list(dispositions.values())}


def collect_project(source, cutoff):
    if isinstance(source, tuple):
        kind, path = source
        if kind == "sqlite":
            return collect_project_sqlite(path, cutoff)
        return collect_project_dir(path, cutoff)
    if os.path.isfile(source):
        return collect_project_sqlite(source, cutoff)
    return collect_project_dir(source, cutoff)


def server_projects(data_dir, names):
    index = load_json(os.path.join(data_dir, "projects.json"))
    if not index or not isinstance(index.get("projects"), list):
        sys.exit("no projects.json in the kander server data directory: " + data_dir)
    projects = os.path.join(data_dir, "projects")
    found = {}
    for project in index["projects"]:
        name, pid = project.get("name") or "", project.get("id") or ""
        suffix = pid[2:] if pid.startswith("p-") else pid
        db = os.path.join(projects, name + "-" + suffix, "project.sqlite")
        if os.path.isfile(db):
            found[name] = ("sqlite", db)
            continue
        db_matches = glob.glob(os.path.join(projects, "*-" + suffix, "project.sqlite"))
        if len(db_matches) == 1:
            found[name] = ("sqlite", db_matches[0])
            continue
        board = os.path.join(projects, name + "-" + suffix, "board")
        if not os.path.isdir(board):
            matches = glob.glob(os.path.join(projects, "*-" + suffix, "board"))
            if len(matches) != 1:
                sys.exit("no board directory or project.sqlite for project %s (%s)" % (name, pid))
            board = matches[0]
        found[name] = ("dir", os.path.join(board, "done"))
    missing = [n for n in names if n not in found]
    if missing:
        sys.exit("unknown project: " + ", ".join(missing) + " (known: " + ", ".join(sorted(found)) + ")")
    return [(n, found[n]) for n in sorted(found) if not names or n in names]


def v1_projects(specs):
    out = []
    for spec in specs:
        name, sep, root = spec.partition("=")
        done = os.path.join(os.path.expanduser(root), "kanban", "done")
        if not sep or not os.path.isdir(done):
            sys.exit("not a NAME=PROJECT_ROOT with kanban/done/: " + spec)
        out.append((name, ("dir", done)))
    return out


def main():
    parser = argparse.ArgumentParser(description=DESCRIPTION, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--out", required=True)
    parser.add_argument("--cutoff", default="99999999", help="last card ID date to include, YYYYMMDD")
    parser.add_argument("--server", nargs="?", const=DEFAULT_SERVER, metavar="DATA_DIR",
                        help="read the v2 boards of a kander server data directory (default " + DEFAULT_SERVER + ")")
    parser.add_argument("--project", action="append", default=[], metavar="NAME",
                        help="with --server, only this project; repeatable")
    parser.add_argument("projects", nargs="*", metavar="NAME=PROJECT_ROOT")
    args = parser.parse_args()
    if args.server is not None and args.projects:
        parser.error("--server and NAME=PROJECT_ROOT arguments are mutually exclusive")
    if args.server is None and not args.projects:
        parser.error("give NAME=PROJECT_ROOT arguments or --server")
    if args.project and args.server is None:
        parser.error("--project needs --server")
    if args.server is not None:
        boards = server_projects(os.path.expanduser(args.server), args.project)
    else:
        boards = v1_projects(args.projects)
    data = {"cutoff": args.cutoff, "projects": {}}
    for name, source in boards:
        data["projects"][name] = collect_project(source, args.cutoff)
    with open(args.out, "w", encoding="utf-8") as f:
        json.dump(data, f, ensure_ascii=False)
    for name, p in data["projects"].items():
        print("%s: %d cards, %d runs, %d batches, %d dispositions" % (
            name, len(p["cards"]), len(p["runs"]), len(p["batches"]), len(p["dispositions"])))


if __name__ == "__main__":
    main()
