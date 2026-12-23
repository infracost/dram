"""Write Claude Code session logs from a pack's evaluation fixtures.

Each showcased pattern's fixture packet (patterns/<id>/eval/fixtures/<case>.json)
becomes the sessions of one project under HOME/.claude/projects, re-dated so
every pattern's sessions fall inside the last two weeks. Prompts, tool calls,
tool results and replies keep the packet's text and order, so the history
Dram digests carries the prompts the packet's recorded answer cites. Packets
rarely record token usage; turns without it get a plausible synthetic usage,
so the history has a cost for Dram's estimates to work from.

Usage: sessions.py PACK_DIR HOME WORK CASE PATTERN...
"""

import datetime as dt
import json
import os
import re
import subprocess
import sys
import uuid

DEFAULT_MODEL = "claude-opus-5"
VERSION = "2.1.300"
# Fixtures recorded on models Dram's price catalog no longer lists get a model
# it does, so their turns have a cost to estimate from.
MODELS = {"claude-opus-4-1": DEFAULT_MODEL}


# Each project gets a Makefile with the targets its sessions run, using the
# test command of the language its files are in, so a recommendation that
# names one points at something real when Claude Code reads the project.
TEST_COMMANDS = [(".go", "go test ./..."), (".py", "pytest -q"), (".rb", "bin/rails test"),
                 (".ts", "npm test"), (".tsx", "npm test"), (".js", "npm test")]


def makefile(packet_text):
    test = "go test ./..."
    for ext, command in TEST_COMMANDS:
        if re.search(r"[\w/.-]+" + re.escape(ext) + r"\b", packet_text):
            test = command
            break
    return (".PHONY: test lint integration migrate-docker\n\n"
            f"test:\n\t{test}\n\n"
            "lint:\n\tpre-commit run --all-files\n\n"
            "integration:\n\tdocker compose run --rm app make test\n\n"
            "migrate-docker:\n\tdocker compose run --rm app bin/migrate\n")


def go_module(name):
    """A small Go module whose tests pass, so `make test` really runs: a
    recommendation that gates on it works when Claude Code applies it."""
    return {
        "go.mod": f"module example.com/{name}\n\ngo 1.21\n",
        "internal/orders/page.go": """package orders

// Page returns the items on page n (from 1) of the given size.
func Page[T any](items []T, n, size int) []T {
	if n < 1 || size < 1 {
		return nil
	}
	start := (n - 1) * size
	if start >= len(items) {
		return nil
	}
	return items[start:min(start+size, len(items))]
}
""",
        "internal/orders/page_test.go": """package orders

import "testing"

func TestPageBounds(t *testing.T) {
	items := []int{1, 2, 3, 4, 5}
	if got := Page(items, 2, 2); len(got) != 2 || got[0] != 3 {
		t.Fatalf("page 2 = %v", got)
	}
	if got := Page(items, 3, 2); len(got) != 1 || got[0] != 5 {
		t.Fatalf("last page = %v", got)
	}
	if got := Page(items, 4, 2); got != nil {
		t.Fatalf("past the end = %v", got)
	}
}
""",
    }


def parse_time(s):
    return dt.datetime.fromisoformat(s.replace("Z", "+00:00"))


def fmt_time(t):
    return t.astimezone(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%S.000Z")


def tool_call(text):
    """'Edit {"file_path": "x"}' -> ("Edit", {"file_path": "x"})."""
    name, _, rest = text.partition(" ")
    try:
        args = json.loads(rest) if rest.strip() else {}
    except json.JSONDecodeError:
        args = {"command": rest}
    return name, args if isinstance(args, dict) else {"value": args}


def project_dir(path):
    return re.sub(r"[^a-zA-Z0-9]", "-", path)


def git_repo(path, when, packet_text):
    if os.path.isdir(os.path.join(path, ".git")):
        return
    os.makedirs(path, exist_ok=True)
    env = dict(os.environ, GIT_AUTHOR_NAME="Demo", GIT_AUTHOR_EMAIL="demo@example.invalid",
               GIT_COMMITTER_NAME="Demo", GIT_COMMITTER_EMAIL="demo@example.invalid",
               GIT_AUTHOR_DATE=when, GIT_COMMITTER_DATE=when)
    run = lambda *a: subprocess.run(["git", "-C", path, *a], env=env, check=True, capture_output=True)
    run("init", "-q", "-b", "main")
    with open(os.path.join(path, "README.md"), "w") as f:
        f.write("# " + os.path.basename(path) + "\n")
    files = {"Makefile": makefile(packet_text)}
    if "go test" in files["Makefile"]:
        files.update(go_module(os.path.basename(path)))
    for name, text in files.items():
        os.makedirs(os.path.dirname(os.path.join(path, name)), exist_ok=True)
        with open(os.path.join(path, name), "w") as f:
            f.write(text)
    run("add", "README.md", *files)
    run("commit", "-q", "-m", "Initial commit")


def convert(pattern, packet, home, work, end):
    evidence = {e["id"]: e for e in packet["evidence"]}
    usage = {u["id"].rsplit("-u", 1)[0]: u for u in packet.get("usage", []) if u.get("id", "").endswith("-u")}
    stamps = [parse_time(e["timestamp"]) for e in packet["evidence"] if e.get("timestamp")]
    shift = end - max(stamps)
    for meta_session in packet["activity"]["sessions"]:
        meta = meta_session["meta"]
        cwd = os.path.join(work, os.path.basename(meta["cwd"].rstrip("/")))
        first = min(parse_time(evidence[i]["timestamp"]) for r in meta_session["work_records"] for i in r["evidence_ids"]) + shift
        git_repo(cwd, fmt_time(first - dt.timedelta(days=30)), json.dumps(packet))
        sid = str(uuid.uuid5(uuid.NAMESPACE_URL, f"dram-demo/{pattern}/{meta['session_id']}"))
        branch = (meta.get("git_branches") or ["main"])[0]
        ids = [i for r in meta_session["work_records"] for i in r["evidence_ids"]]
        lines, parent, ctx, n, model = [], None, 18000, 0, DEFAULT_MODEL
        pending = []  # tool_use ids still waiting for a result

        def entry(kind, message, when, **extra):
            nonlocal parent, n
            n += 1
            u = str(uuid.uuid5(uuid.NAMESPACE_URL, f"{sid}/{n}"))
            line = {"parentUuid": parent, "isSidechain": False, "type": kind, "message": message,
                    "uuid": u, "timestamp": fmt_time(when), "userType": "external", "entrypoint": "cli",
                    "cwd": cwd, "sessionId": sid, "version": VERSION, "gitBranch": branch}
            line.update(extra)
            lines.append(line)
            parent = u

        def usage_for(prompt_id):
            nonlocal ctx
            u = usage.get(prompt_id)
            if u and u.get("tokens"):
                t = u["tokens"]
                model = u.get("model") or DEFAULT_MODEL
                return MODELS.get(model, model), {
                    "input_tokens": 1200, "cache_read_input_tokens": max(t.get("input_tokens", 0) - 1200, 0),
                    "cache_creation_input_tokens": 0, "output_tokens": t.get("output_tokens", 400)}
            ctx += 6000
            return DEFAULT_MODEL, {"input_tokens": 1500, "cache_read_input_tokens": ctx,
                                   "cache_creation_input_tokens": 3500, "output_tokens": 700}

        def close_pending(when):
            while pending:
                tid = pending.pop(0)
                entry("user", {"role": "user", "content": [{"type": "tool_result", "tool_use_id": tid, "content": "Done."}]}, when)

        prompt_id = None
        for i in ids:
            e = evidence[i]
            when = parse_time(e["timestamp"]) + shift
            role = e["role"]
            if role == "user":
                close_pending(when)
                prompt_id = e["id"]
                entry("user", {"role": "user", "content": e["text"]}, when)
            elif role == "tool_call":
                close_pending(when)
                name, args = tool_call(e["text"])
                model, use = usage_for(prompt_id)
                tid = "toolu_" + uuid.uuid5(uuid.NAMESPACE_URL, f"{sid}/{e['id']}").hex[:20]
                entry("assistant", {"id": "msg_" + tid[6:], "role": "assistant", "model": model,
                                    "content": [{"type": "tool_use", "id": tid, "name": name, "input": args}],
                                    "usage": use}, when)
                pending.append(tid)
            elif role == "tool_result":
                tid = pending.pop(0) if pending else "toolu_orphan"
                result = {"type": "tool_result", "tool_use_id": tid, "content": e["text"]}
                if e.get("tool_error"):
                    result["is_error"] = True
                entry("user", {"role": "user", "content": [result]}, when)
            elif role == "assistant":
                close_pending(when)
                model, use = usage_for(prompt_id)
                mid = "msg_" + uuid.uuid5(uuid.NAMESPACE_URL, f"{sid}/{e['id']}").hex[:20]
                entry("assistant", {"id": mid, "role": "assistant", "model": model,
                                    "content": [{"type": "text", "text": e["text"]}], "usage": use}, when)
        out = os.path.join(home, ".claude", "projects", project_dir(cwd))
        os.makedirs(out, exist_ok=True)
        with open(os.path.join(out, sid + ".jsonl"), "w") as f:
            for line in lines:
                f.write(json.dumps(line) + "\n")


def main():
    pack, home, work, case, patterns = sys.argv[1], sys.argv[2], sys.argv[3], sys.argv[4], sys.argv[5:]
    now = dt.datetime.now(dt.timezone.utc).replace(minute=0, second=0, microsecond=0)
    for n, pattern in enumerate(patterns):
        path = os.path.join(pack, "patterns", pattern, "eval", "fixtures", case + ".json")
        with open(path) as f:
            packet = json.load(f)
        # The newest pattern ends a day ago; each earlier one a day before it.
        convert(pattern, packet, home, work, now - dt.timedelta(days=1 + n))
        print(f"sessions for {pattern}")


if __name__ == "__main__":
    main()
