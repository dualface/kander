import argparse
from collections import Counter, defaultdict
from datetime import date, datetime, timedelta, timezone
import json
import os
from pathlib import Path
import re
from statistics import median
import subprocess
import sys
from typing import NamedTuple


class Excluded(Exception):
    pass


def require(condition, reason):
    if not condition:
        raise Excluded(reason)


def command(*args):
    result = subprocess.run(args, capture_output=True, text=True, encoding="utf-8")
    if result.returncode:
        raise RuntimeError(f"{args[0]} {args[1]} failed ({result.returncode})")
    return result.stdout


def board(*args):
    return json.loads(command("kander", *args, "--json"))


def fingerprints():
    result = {}
    for release in (18, 19, 31, 32):
        entry = command("git", "show", f"v2.0.0-beta.{release}:rules/KANDER-AGENTS.md")
        section = entry.split("## Every Session\n", 1)[1].split("\n## ", 1)[0]
        result[section.strip()] = f"old.{release}" if release < 32 else "new.32"
    return result


class Startup:
    def __init__(self, signatures, branch):
        self.signatures = signatures
        self.branch = branch
        self.branch_seen = False
        self.entries = set()
        self.guides = set()

    def observe(self, text):
        self.branch_seen |= self.branch in text
        if "# Kander Workflow Rules Entry" in text:
            matched = {family for body, family in self.signatures.items() if body in text}
            self.entries.update(matched or {"unknown"})
        if "# Executing a Card\n" in text:
            self.guides.add("old")
        if "# Executing a Standalone Card\n" in text:
            self.guides.add("new")

    def version(self):
        phases = {family.partition(".")[0] for family in self.entries}
        if len(self.entries) == 1 and phases == self.guides:
            return next(iter(phases))
        return "unknown"


class Usage(NamedTuple):
    inputs: int
    cached: int
    outputs: int

    def __add__(self, other):
        return Usage(self.inputs + other.inputs, self.cached + other.cached, self.outputs + other.outputs)

    @property
    def total(self):
        return self.inputs + self.outputs


ZERO = Usage(0, 0, 0)


def tokens(data, name):
    n = data.get(name)
    require(type(n) is int and n >= 0, "missing_usage")
    return n


def codex_usage(data):
    usage = Usage(tokens(data, "input_tokens"), tokens(data, "cached_input_tokens"), tokens(data, "output_tokens"))
    require(usage.cached <= usage.inputs and usage.total == tokens(data, "total_tokens"), "invalid_usage")
    return usage


class Measurement(NamedTuple):
    model: str
    effort: str
    usage: Usage
    calls: int
    compactions: int
    compact_tokens: int
    repeats: int
    cache_exceeds_input: int = 0


def codex(events, session, branch, startup):
    responses = {}
    snapshots = []
    seen = set()
    turns = set()
    open_turn = None
    contexts = set()
    compact = set()
    repeats = 0
    previous = ZERO
    cumulative = ZERO
    last_response = None
    meta = False
    for event in events:
        kind, item = event["type"], event["payload"]
        if kind == "session_meta":
            require(item["id"] == session and (item.get("git") or {}).get("branch") == branch, "attribution")
            meta = True
        elif kind == "turn_context":
            contexts.add((item.get("model"), item.get("effort")))
        elif kind == "response_item" and len(responses) < 20 and item["type"] in ("custom_tool_call_output", "function_call_output"):
            output = item.get("output", "")
            if isinstance(output, list):
                for part in output:
                    if isinstance(part, dict):
                        startup.observe(part.get("text", ""))
            elif isinstance(output, str):
                startup.observe(output)
        elif kind == "event_msg" and item["type"] == "task_started":
            turn = item["turn_id"]
            if turn not in turns:
                require(not open_turn, "incomplete_turn")
                turns.add(turn)
                open_turn = turn
        elif kind == "event_msg" and item["type"] == "task_complete":
            if item["turn_id"] == open_turn:
                open_turn = None
        elif kind == "token_usage_record":
            key = item.get("response_id")
            require(key and item.get("thread_id") == session and item.get("session_id") == session, "attribution")
            usage = codex_usage(item.get("usage") or {})
            total = codex_usage(item.get("thread_token_usage") or {})
            record = (usage, total, item.get("model"), item.get("turn_id"))
            if key in responses:
                require(responses[key] == record, "conflicting_replay")
                repeats += 1
            else:
                require(open_turn and open_turn == item.get("turn_id"), "incomplete_turn")
                require(usage.total > 0 and cumulative + usage == total, "missing_usage")
                responses[key] = record
                cumulative = total
            last_response = key
        elif kind == "compacted":
            require(last_response is not None, "missing_usage")
            compact.add(last_response)
        elif kind == "event_msg" and item["type"] == "token_count":
            info = item.get("info") or {}
            total = codex_usage(info.get("total_token_usage") or {})
            if total in seen:
                repeats += 1
                continue
            usage = codex_usage(info.get("last_token_usage") or {})
            require(usage.total > 0 and previous + usage == total, "missing_usage")
            seen.add(total)
            snapshots.append(usage)
            previous = total
    require(meta, "attribution")
    require(turns and not open_turn and turns == {r[3] for r in responses.values()}, "incomplete_turn")
    require(snapshots and responses, "missing_usage")
    regular = [r[0] for key, r in responses.items() if key not in compact]
    require(snapshots == regular or snapshots == [r[0] for r in responses.values()], "missing_usage")
    require(len(contexts) == 1, "unknown_model")
    model, effort = contexts.pop()
    require(all(r[2] == model for r in responses.values()), "unknown_model")
    return Measurement(model, effort, cumulative, len(responses), len(compact),
                       sum(responses[key][0].total for key in compact), repeats)


def agyc(events, startup):
    usage = ZERO
    models = set()
    steps = {}
    calls = compactions = compact_tokens = repeats = cache_exceeds_input = 0
    last = None
    for item in events:
        kind = item["type"]
        index = item["step_index"]
        step = tuple(item.get(k) for k in ("type", "created_at", "status", "model", "input_tokens",
                                          "cache_read_tokens", "output_tokens"))
        if index in steps:
            require(steps[index] == step, "conflicting_replay")
            repeats += 1
            continue
        require(index == len(steps), "step_gap")
        if not steps:
            require(kind == "USER_INPUT", "attribution")
        steps[index] = step
        last = item
        if kind == "GENERIC" and calls < 20:
            startup.observe(item.get("content", ""))
        if kind not in ("PLANNER_RESPONSE", "CHECKPOINT"):
            require("input_tokens" not in item and "output_tokens" not in item, "unknown_usage")
            continue
        require(item.get("status") == "DONE", "incomplete_turn")
        hit = tokens(item, "cache_read_tokens")
        uncached = tokens(item, "input_tokens")
        cache_exceeds_input += hit > uncached
        current = Usage(uncached + hit, hit, tokens(item, "output_tokens"))
        require(current.total > 0, "missing_usage")
        usage += current
        calls += 1
        if kind == "CHECKPOINT":
            compactions += 1
            compact_tokens += current.total
        else:
            models.add(item.get("model"))
    require(last and last["type"] == "PLANNER_RESPONSE" and not last.get("tool_calls"), "incomplete_turn")
    require(len(models) == 1, "unknown_model")
    return Measurement(models.pop(), "-", usage, calls, compactions, compact_tokens, repeats, cache_exceeds_input)


def local_time(value):
    return datetime.fromisoformat(value.replace("Z", "+00:00")).astimezone(timezone(timedelta(hours=8))).replace(tzinfo=None)


def events_in_window(stream, header):
    start = datetime.fromisoformat(header["STARTED_AT"])
    finish = datetime.fromisoformat(header["FINISHED_AT"])
    for line in stream:
        event = json.loads(line)
        at = local_time(event.get("timestamp") or event["created_at"])
        require(start - timedelta(minutes=1) <= at <= finish + timedelta(minutes=5), "outside_execution")
        yield event


def rollout_index():
    root = Path(os.environ.get("CODEX_HOME", Path.home() / ".codex"))
    paths = defaultdict(list)
    for folder in ("sessions", "archived_sessions"):
        for path in (root / folder).rglob("rollout-*.jsonl*"):
            match = re.search(r"([0-9a-f-]{36})\.jsonl(?:\.zst)?$", path.name)
            if match:
                paths[match[1]].append(path)
    return paths


def measure(header, session, paths, startup):
    if header["OWNER"] == "codex":
        candidates = paths.get(session, [])
        require(len(candidates) == 1, "missing_or_ambiguous_rollout")
        path = candidates[0]
        require(path.suffix == ".jsonl", "compressed_rollout")
    else:
        path = Path.home() / ".gemini/antigravity-cli/brain" / session / ".system_generated/logs/transcript.jsonl"
    require(path.is_file(), "missing_or_ambiguous_rollout")
    with path.open(encoding="utf-8") as stream:
        events = events_in_window(stream, header)
        if header["OWNER"] == "codex":
            result = codex(events, session, header["TASK_BRANCH"], startup)
        else:
            result = agyc(events, startup)
            require(startup.branch_seen, "attribution")
    require(re.fullmatch(r"(?:gpt-|gemini-)[a-z0-9.-]+", result.model or "") and
            result.effort in {"-", "minimal", "low", "medium", "high", "xhigh"}, "unknown_model")
    return result


def workload(card):
    task = card["task_id"]
    plan = json.loads(board("show", task, "--document", "reviews/plan.json")["text"])
    require(plan["sealed"] and plan["task_ids"] == [task] and len(plan["batches"]) == 1, "review_scope")
    batch = plan["batches"][0]
    roles = batch["requirements"]
    require(roles.get("PMQA") == "required" and roles.get("Security", "").startswith("N/A:"), "review_scope")
    base, head = batch["base"], card["delivery"]["commit"]
    require(all(re.fullmatch("[0-9a-f]{40}", rev) for rev in (base, head)), "unknown_diff")
    diff = command("git", "diff", "--no-ext-diff", "--no-textconv", "--numstat", base, head, "--")
    lines = 0
    for row in diff.splitlines():
        added, deleted, _ = row.split("\t", 2)
        require(added.isdecimal() and deleted.isdecimal(), "unknown_diff")
        lines += int(added) + int(deleted)
    require(lines, "unknown_diff")
    lower = 1 << (lines.bit_length() - 1)
    return f"{lower}-{2 * lower - 1}"


def identity(card, project):
    h = card["header"]
    agent, space, session = h["SESSION"].partition(" ")
    require(space and agent == h["OWNER"] and re.fullmatch("[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}", session),
            "no_session")
    claim, delivery = card.get("claim") or {}, card.get("delivery") or {}
    require(claim.get("generation") == delivery.get("generation") == 1, "generation")
    require(claim.get("execution_id") and claim["execution_id"] == delivery.get("execution_id") and
            h["TASK_BRANCH"] == f"kander-task/{project}/{card['task_id']}/g1", "attribution")
    return session


def summarize(samples):
    if not samples:
        return {"cards": 0}
    total = sum((s.usage for s in samples), ZERO)
    counts = [s.usage.total for s in samples]
    calls = sum(s.calls for s in samples)
    return dict(cards=len(samples), inputs=total.inputs, cached=total.cached, outputs=total.outputs,
                cache_exceeds_input=sum(s.cache_exceeds_input for s in samples),
                median=median(counts), minimum=min(counts), maximum=max(counts),
                calls=calls, median_calls=median(s.calls for s in samples),
                inputs_per_call=round(total.inputs / calls, 1), compactions=sum(s.compactions for s in samples),
                compact_tokens=sum(s.compact_tokens for s in samples), repeats=sum(s.repeats for s in samples))


def compare(old, new):
    result = {"old": summarize(old), "new": summarize(new)}
    if not old or not new:
        result["reason"] = "missing_side"
    elif not result["old"]["median"]:
        result["reason"] = "zero_baseline"
    else:
        before, after = result["old"]["median"], result["new"]["median"]
        result.update(change_pct=round(100 * (after - before) / before, 2), halved=2 * after <= before)
    return result


def select(tasks, until, excluded):
    for t in tasks:
        if not ("2026-12-15" <= t["started_at"] < until and t["finished_at"] and t["finished_at"] < until
                and t["result"] == "completed"):
            continue
        if t.get("task_group") or t.get("flow"):
            excluded["group_or_shared"] += 1
        elif t["owner"] not in ("codex", "agyc"):
            excluded["other_agent"] += 1
        else:
            yield t


def run(until):
    snapshot = board("list", "done")
    if snapshot["root"] != "kander-server:kander/":
        raise RuntimeError("Expected the Kander project")
    paths = rollout_index()
    signatures = fingerprints()
    excluded = Counter()
    cards = []
    sessions = Counter()
    for task in select(snapshot["tasks"], until, excluded):
        card = board("show", "--brief", task["task_id"])
        agent = task["owner"]
        try:
            require(card["state"] == "done" and card["revision"] == task["revision"] and
                    card["header"]["OWNER"] == agent and not card.get("flow"), "attribution")
            session = identity(card, snapshot["project_id"])
            sessions[session] += 1
            cards.append((card, session))
        except Excluded as e:
            excluded[f"{agent}.{e}"] += 1

    samples = defaultdict(lambda: defaultdict(list))
    agents = defaultdict(lambda: defaultdict(list))
    windows = defaultdict(Counter)
    families = defaultdict(Counter)
    failures = defaultdict(Counter)
    for card, session in cards:
        h = card["header"]
        agent = h["OWNER"]
        startup = Startup(signatures, h["TASK_BRANCH"])
        group = None
        try:
            require(sessions[session] == 1, "ambiguous_session")
            sample = measure(h, session, paths, startup)
            size = workload(card)
            require(h["TYPE"] in {"Bug", "Feature", "Chore", "Research"} and h["SCALE"] in {"S", "M", "L"}
                    and h["DIFFICULTY"] in {"routine", "standard", "hard", "frontier"}, "unknown_workload")
            group = " ".join([agent, sample.model, sample.effort, "PMQA", h["TYPE"], h["SCALE"], h["DIFFICULTY"], size])
            series = startup.version()
            require(series != "unknown", "unknown_version")
            samples[group][series].append(sample)
            agents[agent][series].append(sample)
            windows[f"{agent}.{series}"][h["STARTED_AT"][:10]] += 1
            families[agent][next(iter(startup.entries))] += 1
        except (Excluded, json.JSONDecodeError) as e:
            reason = "invalid_record" if isinstance(e, json.JSONDecodeError) else str(e)
            if group:
                failures[group][reason] += 1
            else:
                excluded[f"{agent}.{startup.version()}.{reason}"] += 1
    groups = {key: dict(compare(samples[key]["old"], samples[key]["new"]), excluded=failures[key])
              for key in sorted(samples.keys() | failures.keys())}
    totals = {a: {k: summarize(v) for k, v in sides.items()} for a, sides in agents.items()}
    return dict(since="2026-12-15", until=until, excluded_before_grouping=excluded, windows=windows, families=families,
                descriptive_only=totals, groups=groups)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--until", type=date.fromisoformat, default=date(2026, 12, 27))
    args = parser.parse_args()
    try:
        print(json.dumps(run(args.until.isoformat()), indent=2, sort_keys=True))
    except (RuntimeError, ValueError, KeyError, TypeError, OSError) as error:
        sys.exit(str(error) if isinstance(error, RuntimeError) else "Cannot read measurement data")
