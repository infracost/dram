"""A stand-in for the claude CLI that replays a pack's recorded answers.

Dram asks the agent CLI one question per pattern. For a showcased pattern this
answers with the recorded answer from the pattern's evaluation fixtures
(patterns/<id>/eval/fixtures/<case>.answer.json), with each citation moved from
the fixture's numbering to the numbering of the history Dram sent: the cited
prompt's text is looked up in the prompt. Every other pattern gets an empty
list. Dram then verifies, figures and saves the answers as it would a model's,
so what the demo shows is what Dram does with those answers.

It answers Dram's --version and --help probes, passes `plugin` commands to the
real CLI (DEMO_REAL_CLAUDE), and never calls a model.

Environment: DEMO_PACK_DIR, DEMO_CASE, DEMO_PATTERNS (space-separated),
DEMO_REAL_CLAUDE, and optionally DEMO_PROMPT_DIR to keep each prompt.
"""

import json
import os
import re
import sys

args = sys.argv[1:]
if args[:1] == ["--version"]:
    print("2.1.300 (Claude Code)")
    sys.exit(0)
if args[:1] == ["--help"]:
    print("--model --output-format --safe-mode --no-session-persistence --tools --json-schema")
    sys.exit(0)
if args[:1] == ["plugin"]:
    real = os.environ["DEMO_REAL_CLAUDE"]
    os.execv(real, [real] + args)
if "--print" not in args:
    sys.exit("claude stub: only Dram's --print calls are answered")

prompt = sys.stdin.read()
schema = json.loads(args[args.index("--json-schema") + 1])
model = args[args.index("--model") + 1] if "--model" in args else "claude-opus-5-5"

keep = os.environ.get("DEMO_PROMPT_DIR")
if keep:
    os.makedirs(keep, exist_ok=True)
    n = len(os.listdir(keep))
    with open(os.path.join(keep, f"{n:03d}.txt"), "w") as f:
        f.write(prompt)


def norm(s):
    return re.sub(r"\s+", " ", s).strip().lower()


def history_prompts(text):
    """{normalised prompt text: "S3:p2"} from the HISTORY section."""
    found, session, turn = {}, None, None
    for line in text.splitlines():
        m = re.match(r"## (S\d+) \|", line)
        if m:
            session = m.group(1)
            continue
        m = re.match(r"- (p\d+) ", line)
        if m and session:
            turn = m.group(1)
            continue
        m = re.match(r"\s+> (.*)", line)
        if m and session and turn:
            found.setdefault(norm(m.group(1)), f"{session}:{turn}")
            turn = None
    return found


def packet_prompts(packet):
    """{"S1:p2": prompt text} in the fixture's own numbering."""
    evidence = {e["id"]: e for e in packet["evidence"]}
    out = {}
    for s, session in enumerate(packet["activity"]["sessions"], 1):
        p = 0
        for record in session["work_records"]:
            for i in record["evidence_ids"]:
                e = evidence[i]
                if e["role"] == "user" and e.get("prompt"):
                    p += 1
                    out[f"S{s}:p{p}"] = e["text"]
    return out


def lookup(text, prompts):
    key = norm(text)
    if key in prompts:
        return prompts[key]
    # The digest shortens long prompts; match on the start instead.
    for shown, ref in prompts.items():
        head = shown.rstrip(".… ")
        if len(head) >= 30 and key.startswith(head[:60]):
            return ref
    return None


def answer_for(pattern_key):
    """The recorded items for glenngillen.<id>-style keys, or []."""
    pack_id, _, pattern = pattern_key.partition(".")
    if pattern not in os.environ.get("DEMO_PATTERNS", "").split():
        return []
    base = os.path.join(os.environ["DEMO_PACK_DIR"], "patterns", pattern, "eval", "fixtures", os.environ.get("DEMO_CASE", "pos-1"))
    with open(base + ".json") as f:
        packet = json.load(f)
    with open(base + ".answer.json") as f:
        items = json.load(f)["items"]
    cited = packet_prompts(packet)
    shown = history_prompts(prompt)
    out = []
    for item in items:
        refs = [lookup(cited.get(c, ""), shown) for c in item.get("citations", [])]
        item = dict(item, citations=[r for r in refs if r], keywords=item.get("keywords", []))
        out.append(item)
    return out


output = {key: answer_for(key) for key in schema.get("properties", {})}
print(json.dumps({
    "type": "result",
    "subtype": "success",
    "is_error": False,
    "model": model,
    "usage": {"input_tokens": len(prompt) // 4, "output_tokens": 900},
    "structured_output": output,
}))
