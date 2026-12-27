import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import measure as m


def event(kind, **fields):
    return {"type": kind, "payload": fields}


def turn(kind, number):
    return event("event_msg", type=kind, turn_id=number)


def counters(inputs, cached, outputs):
    return dict(input_tokens=inputs, cached_input_tokens=cached, output_tokens=outputs, total_tokens=inputs + outputs)


def response(key, usage, total, number=1):
    return event("token_usage_record", session_id="s", thread_id="s", response_id=key, model="gpt-test",
                 turn_id=number, usage=usage, thread_token_usage=total)


def count(usage, total):
    return event("event_msg", type="token_count", info={"total_token_usage": total, "last_token_usage": usage})


def planner(index, **fields):
    data = dict(type="PLANNER_RESPONSE", step_index=index, status="DONE", model="gemini-test",
                input_tokens=10, cache_read_tokens=40, output_tokens=5)
    data.update(fields)
    return data


class CodexTests(unittest.TestCase):
    def setUp(self):
        first = counters(100, 60, 12)
        self.first = [event("session_meta", id="s", git={"branch": "branch"}), turn("task_started", 1),
                      event("turn_context", model="gpt-test", effort="high"),
                      response("a", first, first), count(first, first)]

    def measure(self, rows):
        return m.codex(rows, "s", "branch", m.Startup({}, "branch"))

    def test_resumed_turn_replays_history_and_retries_once(self):
        second = counters(30, 20, 4)
        total = counters(130, 80, 16)
        rows = self.first + [turn("task_complete", 1), turn("task_started", 2), *self.first[-2:],
                             response("b", second, total, 2), count(second, total), self.first[-1],
                             turn("task_complete", 2)]
        result = self.measure(rows)
        self.assertEqual((result.usage, result.usage.total, result.calls, result.repeats),
                         (m.Usage(130, 80, 16), 146, 2, 3))

    def test_compaction_with_and_without_token_count(self):
        compact = counters(40, 15, 2)
        total = counters(140, 75, 14)
        final = counters(5, 1, 3)
        end = counters(145, 76, 17)
        for included in (True, False):
            rows = self.first + [response("b", compact, total), event("compacted")]
            if included:
                rows.append(count(compact, total))
            rows.extend([response("c", final, end), count(final, end if included else counters(105, 61, 15)),
                         turn("task_complete", 1)])
            sample = self.measure(rows)
            self.assertEqual((sample.usage.total, sample.compact_tokens, sample.calls), (162, 42, 3))

    def test_incomplete_usage(self):
        for rows, reason in [
            (self.first, "incomplete_turn"),
            (self.first[:-1] + [turn("task_complete", 1)], "missing_usage"),
            (self.first + [count(counters(1, 0, 1), counters(104, 60, 14))], "missing_usage"),
            (self.first + [response("a", counters(2, 0, 1), counters(102, 60, 13))], "conflicting_replay"),
            (self.first + [count({}, counters(101, 61, 12))], "missing_usage"),
            (self.first + [count(counters(1, 2, 1), counters(101, 62, 13))], "invalid_usage"),
            (self.first[:3] + [response("b", counters(1, 0, 2), counters(110, 30, 4))], "missing_usage"),
        ]:
            with self.subTest(reason=reason), self.assertRaisesRegex(m.Excluded, reason):
                self.measure(rows)


class AgycTests(unittest.TestCase):
    def setUp(self):
        self.start = {"type": "USER_INPUT", "step_index": 0}

    def test_checkpoints_and_replayed_steps(self):
        rows = [self.start, planner(1), planner(1), planner(2, type="CHECKPOINT"), planner(3)]
        result = m.agyc(rows, m.Startup({}, "branch"))
        self.assertEqual((result.usage, result.calls, result.repeats, result.compact_tokens),
                         (m.Usage(150, 120, 15), 3, 1, 55))

    def test_unusable_steps(self):
        for steps, reason in [
            ([planner(2)], "step_gap"),
            ([planner(1, tool_calls=[1])], "incomplete_turn"),
            ([planner(1, output_tokens=None)], "missing_usage"),
            ([planner(1), planner(1, output_tokens=6)], "conflicting_replay"),
            ([planner(1), planner(2, model="gemini-other")], "unknown_model"),
        ]:
            with self.subTest(reason=reason), self.assertRaisesRegex(m.Excluded, reason):
                m.agyc([self.start, *steps], m.Startup({}, "branch"))


class ReportTests(unittest.TestCase):
    def test_version_requires_consistent_entry_and_guide(self):
        evidence = m.Startup({"first sample": "old.19", "second sample": "old.31"}, "branch")
        evidence.observe("# Kander Workflow Rules Entry\nfirst sample")
        self.assertEqual(evidence.version(), "unknown")
        evidence.observe("# Executing a Card\n")
        self.assertEqual(evidence.version(), "old")
        evidence.observe("# Kander Workflow Rules Entry\nsecond sample")
        self.assertEqual(evidence.version(), "unknown")

    def test_median_threshold_and_undefined_changes(self):
        def sample(n):
            return m.Measurement("test", "-", m.Usage(n, 0, 0), 1, 0, 0, 0)

        old = [sample(100), sample(200)]
        comparison = m.compare(old, [sample(50), sample(75), sample(1000)])
        self.assertEqual(comparison["old"]["median"], 150)
        self.assertEqual(comparison["change_pct"], -50)
        self.assertTrue(comparison["halved"])
        self.assertFalse(m.compare(old, [sample(76)])["halved"])
        self.assertEqual(m.compare([sample(0)], old)["reason"], "zero_baseline")
        self.assertEqual(m.compare([], old)["reason"], "missing_side")

    def test_project_to_aggregate(self):
        session = "00000000-0000-0000-0000-000000000001"
        task = dict(task_id="sample", owner="agyc", revision=1, started_at="2026-12-24 09:00",
                    finished_at="2026-12-24 09:02", result="completed")
        header = dict(OWNER="agyc", SESSION="agyc " + session, STARTED_AT=task["started_at"],
                      FINISHED_AT=task["finished_at"], TYPE="Bug", SCALE="S", DIFFICULTY="hard",
                      TASK_BRANCH="kander-task/p/sample/g1")
        claim = dict(generation=1, execution_id="execution")
        card = dict(state="done", task_id="sample", revision=1, header=header, claim=claim,
                    delivery=dict(claim, commit="a" * 40))
        batch = dict(base="b" * 40, requirements={"PMQA": "required", "Security": "N/A: test"})
        plan = dict(sealed=True, task_ids=["sample"], batches=[batch])
        rows = [dict(type="USER_INPUT", step_index=0, content="private"),
                dict(type="GENERIC", step_index=1, content=header["TASK_BRANCH"] + "\n# Kander Workflow Rules Entry\nphase\n# Executing a Standalone Card\n"),
                planner(2)]
        snapshot = dict(root="kander-server:kander/", project_id="p",
                        tasks=[dict(task, flow={"role": "tail"}), dict(task, owner="other"), task])
        with tempfile.TemporaryDirectory() as root, patch.object(Path, "home", return_value=Path(root)):
            path = Path(root) / ".gemini/antigravity-cli/brain" / session / ".system_generated/logs/transcript.jsonl"
            path.parent.mkdir(parents=True)
            path.write_text("".join(json.dumps(dict(row, created_at="2026-12-24T01:01:00Z")) + "\n" for row in rows))
            with patch.object(m, "board", side_effect=[snapshot, card, {"text": json.dumps(plan)}]), \
                    patch.object(m, "fingerprints", return_value={"phase": "new"}), \
                    patch.object(m, "rollout_index", return_value={}), \
                    patch.object(m, "command", return_value="99\t1\tprivate\n"):
                result = m.run("2026-12-27")
        self.assertEqual(result["excluded_before_grouping"], {"group_or_shared": 1, "other_agent": 1})
        self.assertEqual(result["groups"]["agyc gemini-test - PMQA Bug S hard 64-127"]["new"]["median"], 55)
        for raw in (session, "sample", "private", root):
            self.assertNotIn(raw, json.dumps(result))


if __name__ == "__main__":
    unittest.main()
