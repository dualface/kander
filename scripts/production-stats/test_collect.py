import json
import os
import pathlib
import shutil
import sqlite3
import stat
import subprocess
import sys
import tempfile
import unittest

SCRIPT = pathlib.Path(__file__).resolve().parent / "collect.py"
sys.path.insert(0, str(SCRIPT.parent))
import collect


SPEC_A = (
    "# Alpha task\n\n"
    "- TYPE: Feature\n"
    "- SIZE: large\n"
    "- OWNER: codex\n"
    "- SESSION: codex sess-123\n"
    "- STARTED_AT: 2026-12-01 10:00\n"
    "- FINISHED_AT: 2026-12-01 11:30\n"
    "- MODELS: gpt-5\n\n"
    "## GOAL\n\nShip feature.\n"
)

SPEC_B = (
    "# Beta task\n\n"
    "- 类型: Bug\n"
    "- SIZE: small\n"
    "- 负责人: claude\n"
    "- 会话: claude sess-456\n"
    "- 开始时间: 2026-12-02 09:00\n"
    "- 完成时间: 2026-12-02 09:45\n\n"
    "## GOAL\n\nFix bug.\n"
)

SPEC_AFTER_CUTOFF = (
    "# Late task\n\n"
    "- TYPE: Chore\n"
    "- SIZE: small\n"
    "- OWNER: codex\n"
    "- STARTED_AT: 2026-12-20 09:00\n"
    "- FINISHED_AT: 2026-12-20 09:15\n"
)

SIDECAR_1 = json.dumps({
    "run_id": "run-1",
    "batch_id": "batch-1",
    "role": "PMQA",
    "reviewer": "codex",
    "model": "gpt-5",
    "effort": "high",
    "commit": "a" * 40,
    "task_ids": ["20261201-alpha-task"],
    "execution_status": "ok",
    "created_at": "2026-12-01T11:00:00Z",
})

ASSIGNMENT_1 = json.dumps({
    "items": {"F-1": ["20261201-alpha-task"]},
})

REPORT_1 = (
    "Review summary.\n\n"
    "```kander-findings\n"
    + json.dumps({
        "FINDINGS": [{"id": "F-1", "tier": "high"}],
        "NON_BLOCKING": [{"id": "N-1", "tier": "low"}],
    })
    + "\n```\n"
)

DISP_1_OLD = json.dumps({
    "run_id": "run-1",
    "finding_id": "F-1",
    "task_id": "20261201-alpha-task",
    "status": "confirmed",
    "recorded_at": "2026-12-01T11:05:00Z",
})

DISP_1_NEW = json.dumps({
    "run_id": "run-1",
    "finding_id": "F-1",
    "task_id": "20261201-alpha-task",
    "status": "fixed",
    "recorded_at": "2026-12-01T11:10:00Z",
})

BATCH_DISP_1 = json.dumps({
    "batch": {"batch_id": "batch-1", "task_ids": ["20261201-alpha-task"]},
})


def seed_board_dir(done_dir):
    files = {
        "20261201-alpha-task/spec.md": SPEC_A,
        "20261201-alpha-task/reviews/plan.json": '{"plan_id":"p1"}',
        "20261201-alpha-task/reviews/run-1/sidecar.json": SIDECAR_1,
        "20261201-alpha-task/reviews/run-1/assignment.json": ASSIGNMENT_1,
        "20261201-alpha-task/reviews/run-1/report.md": REPORT_1,
        "20261201-alpha-task/reviews/run-1/dispositions/01-old.json": DISP_1_OLD,
        "20261201-alpha-task/reviews/run-1/dispositions/02-new.json": DISP_1_NEW,
        "20261201-alpha-task/reviews/batches/batch-1/disposition.json": BATCH_DISP_1,
        "20261202-beta-task/spec.md": SPEC_B,
        "20261220-late-task/spec.md": SPEC_AFTER_CUTOFF,
    }
    for rel, content in files.items():
        dst = os.path.join(done_dir, rel)
        os.makedirs(os.path.dirname(dst), exist_ok=True)
        with open(dst, "w", encoding="utf-8") as f:
            f.write(content)


def seed_sqlite_db(db_path):
    os.makedirs(os.path.dirname(db_path), exist_ok=True)
    conn = sqlite3.connect(db_path)
    try:
        conn.execute("CREATE TABLE tasks (task_id TEXT PRIMARY KEY, state TEXT NOT NULL)")
        conn.execute("CREATE TABLE task_documents (task_id TEXT NOT NULL, path TEXT NOT NULL, content BLOB NOT NULL, PRIMARY KEY (task_id, path))")
        tasks = [
            ("20261201-alpha-task", "done"),
            ("20261202-beta-task", "done"),
            ("20261220-late-task", "done"),
            ("20261203-working-task", "working"),
        ]
        conn.executemany("INSERT INTO tasks (task_id, state) VALUES (?, ?)", tasks)
        docs = [
            ("20261201-alpha-task", "spec.md", SPEC_A.encode("utf-8")),
            ("20261201-alpha-task", "reviews/plan.json", b'{"plan_id":"p1"}'),
            ("20261201-alpha-task", "reviews/run-1/sidecar.json", SIDECAR_1.encode("utf-8")),
            ("20261201-alpha-task", "reviews/run-1/assignment.json", ASSIGNMENT_1.encode("utf-8")),
            ("20261201-alpha-task", "reviews/run-1/report.md", REPORT_1.encode("utf-8")),
            ("20261201-alpha-task", "reviews/run-1/dispositions/01-old.json", DISP_1_OLD.encode("utf-8")),
            ("20261201-alpha-task", "reviews/run-1/dispositions/02-new.json", DISP_1_NEW.encode("utf-8")),
            ("20261201-alpha-task", "reviews/batches/batch-1/disposition.json", BATCH_DISP_1.encode("utf-8")),
            ("20261202-beta-task", "spec.md", SPEC_B.encode("utf-8")),
            ("20261220-late-task", "spec.md", SPEC_AFTER_CUTOFF.encode("utf-8")),
            ("20261203-working-task", "spec.md", SPEC_A.encode("utf-8")),
        ]
        conn.executemany("INSERT INTO task_documents (task_id, path, content) VALUES (?, ?, ?)", docs)
        conn.commit()
    finally:
        conn.close()


class CollectTest(unittest.TestCase):
    def test_sqlite_matches_directory_byte_for_byte(self):
        with tempfile.TemporaryDirectory() as tmp:
            dir_data = os.path.join(tmp, "dir-server")
            dir_proj = os.path.join(dir_data, "projects", "demo-abc123", "board", "done")
            seed_board_dir(dir_proj)
            os.makedirs(dir_data, exist_ok=True)
            with open(os.path.join(dir_data, "projects.json"), "w", encoding="utf-8") as f:
                json.dump({"projects": [{"name": "demo", "id": "p-abc123"}]}, f)

            sql_data = os.path.join(tmp, "sql-server")
            sql_db = os.path.join(sql_data, "projects", "demo-abc123", "project.sqlite")
            seed_sqlite_db(sql_db)
            with open(os.path.join(sql_data, "projects.json"), "w", encoding="utf-8") as f:
                json.dump({"projects": [{"name": "demo", "id": "p-abc123"}]}, f)

            out_dir = os.path.join(tmp, "dir.json")
            out_sql = os.path.join(tmp, "sql.json")
            subprocess.run([sys.executable, "-I", str(SCRIPT), "--out", out_dir, "--cutoff", "20261215", "--server", dir_data], check=True, capture_output=True)
            subprocess.run([sys.executable, "-I", str(SCRIPT), "--out", out_sql, "--cutoff", "20261215", "--server", sql_data], check=True, capture_output=True)

            with open(out_dir, "rb") as f1, open(out_sql, "rb") as f2:
                b_dir = f1.read()
                b_sql = f2.read()
            self.assertEqual(b_sql, b_dir)
            parsed = json.loads(b_sql.decode("utf-8"))
            self.assertEqual(sorted(parsed["projects"]["demo"]["cards"].keys()), ["20261201-alpha-task", "20261202-beta-task"])
            self.assertEqual(parsed["projects"]["demo"]["dispositions"][0]["status"], "fixed")

    def test_zero_write_on_readonly_stopped_dir(self):
        if os.name == "nt":
            self.skipTest("POSIX chmod 0500 read-only test")
        with tempfile.TemporaryDirectory() as tmp:
            data_dir = os.path.join(tmp, "ro-server")
            proj_dir = os.path.join(data_dir, "projects", "moved-abc123")
            db_path = os.path.join(proj_dir, "project.sqlite")
            seed_sqlite_db(db_path)
            with open(os.path.join(data_dir, "projects.json"), "w", encoding="utf-8") as f:
                json.dump({"projects": [{"name": "demo", "id": "p-abc123"}]}, f)
            before = sorted(os.listdir(proj_dir))
            os.chmod(db_path, stat.S_IRUSR)
            os.chmod(proj_dir, stat.S_IRUSR | stat.S_IXUSR)
            os.chmod(data_dir, stat.S_IRUSR | stat.S_IXUSR)
            try:
                out_path = os.path.join(tmp, "ro.json")
                res = subprocess.run([sys.executable, "-I", str(SCRIPT), "--out", out_path, "--server", data_dir, "--project", "demo"], capture_output=True, text=True)
                self.assertEqual(res.returncode, 0, res.stderr)
                after = sorted(os.listdir(proj_dir))
                self.assertEqual(after, before)
                with open(out_path, encoding="utf-8") as f:
                    parsed = json.load(f)
                self.assertEqual(len(parsed["projects"]["demo"]["cards"]), 3)
            finally:
                os.chmod(data_dir, 0o700)
                os.chmod(proj_dir, 0o700)
                os.chmod(db_path, 0o600)

    def test_zero_write_wal_without_shm_on_readonly_production_dir(self):
        if os.name == "nt":
            self.skipTest("POSIX chmod 0500 read-only test")
        with tempfile.TemporaryDirectory() as tmp:
            live_db = os.path.join(tmp, "live", "project.sqlite")
            os.makedirs(os.path.dirname(live_db), exist_ok=True)
            conn = sqlite3.connect(live_db)
            try:
                conn.execute("PRAGMA journal_mode=WAL")
                conn.execute("PRAGMA wal_autocheckpoint=0")
                conn.execute("CREATE TABLE tasks (task_id TEXT PRIMARY KEY, state TEXT NOT NULL)")
                conn.execute("CREATE TABLE task_documents (task_id TEXT NOT NULL, path TEXT NOT NULL, content BLOB NOT NULL, PRIMARY KEY (task_id, path))")
                conn.execute("INSERT INTO tasks (task_id, state) VALUES (?, ?)", ("20261202-beta-task", "done"))
                conn.execute("INSERT INTO task_documents (task_id, path, content) VALUES (?, ?, ?)", ("20261202-beta-task", "spec.md", SPEC_B.encode("utf-8")))
                conn.commit()
                conn.execute("PRAGMA wal_checkpoint(TRUNCATE)")
                conn.execute("INSERT INTO tasks (task_id, state) VALUES (?, ?)", ("20261201-alpha-task", "done"))
                conn.execute("INSERT INTO task_documents (task_id, path, content) VALUES (?, ?, ?)", ("20261201-alpha-task", "spec.md", SPEC_A.encode("utf-8")))
                conn.commit()

                data_dir = os.path.join(tmp, "crash-server")
                proj_dir = os.path.join(data_dir, "projects", "moved-abc123")
                os.makedirs(proj_dir, exist_ok=True)
                with open(os.path.join(data_dir, "projects.json"), "w", encoding="utf-8") as f:
                    json.dump({"projects": [{"name": "demo", "id": "p-abc123"}]}, f)
                crash_db = os.path.join(proj_dir, "project.sqlite")
                shutil.copyfile(live_db, crash_db)
                shutil.copyfile(live_db + "-wal", crash_db + "-wal")
                self.assertGreater(os.path.getsize(crash_db + "-wal"), 0)
                self.assertFalse(os.path.exists(crash_db + "-shm"))
            finally:
                conn.close()

            before = sorted(os.listdir(proj_dir))
            self.assertEqual(before, ["project.sqlite", "project.sqlite-wal"])
            os.chmod(crash_db, stat.S_IRUSR)
            os.chmod(crash_db + "-wal", stat.S_IRUSR)
            os.chmod(proj_dir, stat.S_IRUSR | stat.S_IXUSR)
            os.chmod(data_dir, stat.S_IRUSR | stat.S_IXUSR)
            try:
                out_path = os.path.join(tmp, "wal-ro.json")
                res = subprocess.run([sys.executable, "-I", str(SCRIPT), "--out", out_path, "--server", data_dir, "--project", "demo"], capture_output=True, text=True)
                self.assertEqual(res.returncode, 0, res.stderr)
                after = sorted(os.listdir(proj_dir))
                self.assertEqual(after, before)
                with open(out_path, encoding="utf-8") as f:
                    parsed = json.load(f)
                self.assertEqual(sorted(parsed["projects"]["demo"]["cards"].keys()), ["20261201-alpha-task", "20261202-beta-task"])
            finally:
                os.chmod(data_dir, 0o700)
                os.chmod(proj_dir, 0o700)
                os.chmod(crash_db, 0o600)
                os.chmod(crash_db + "-wal", 0o600)

    def test_help_prints_usage(self):
        res = subprocess.run([sys.executable, "-I", str(SCRIPT), "--help"], capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertIn("project.sqlite", res.stdout)
        self.assertIn("--server", res.stdout)
        self.assertNotIn("None", res.stdout)


if __name__ == "__main__":
    unittest.main()
