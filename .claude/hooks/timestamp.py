#!/usr/bin/env python3
"""Stop hook: checks the form of the reply that ends a turn.

- It starts with the [hh:mm:ss] local time at which it was written (at most
  MAX_AGE seconds before the turn ends).
- A reply longer than five sentences has a TL;DR on its first lines, as the
  owner's global CLAUDE.md asks.
"""
import datetime
import json
import re
import sys

STAMP = re.compile(r"^\s*\[(\d{2}):(\d{2}):(\d{2})\]")
SENTENCE_END = re.compile(r"[.!?…](?=\s|$)")
CODE_BLOCK = re.compile(r"```.*?```", re.S)
MAX_AGE = 120
MAX_SENTENCES = 5


def stamp_age(text: str, now: datetime.datetime) -> float | None:
    m = STAMP.match(text)
    if not m:
        return None
    h, mi, s = (int(g) for g in m.groups())
    stamped = now.replace(hour=h, minute=mi, second=s, microsecond=0)
    age = (now - stamped).total_seconds()
    return age + 86400 if age < -60 else age


def needs_tldr(text: str) -> bool:
    prose = CODE_BLOCK.sub("", text)
    if len(SENTENCE_END.findall(prose)) <= MAX_SENTENCES:
        return False
    head = "\n".join(STAMP.sub("", prose, count=1).strip().splitlines()[:2])
    return "TL;DR" not in head


def main() -> int:
    data = json.load(sys.stdin)
    if data.get("hook_event_name") != "Stop" or data.get("stop_hook_active"):
        return 0
    text = data.get("last_assistant_message") or ""
    if not text.strip():
        return 0
    now = datetime.datetime.now()
    problems = []
    age = stamp_age(text, now)
    if age is None:
        problems.append("has no [hh:mm:ss] stamp")
    elif age > MAX_AGE:
        problems.append(f"carries a stamp {int(age)} s old")
    if needs_tldr(text):
        problems.append("is longer than five sentences and does not open with a TL;DR line")
    if not problems:
        return 0
    stamp = now.strftime("%H:%M:%S")
    missing = f"[{stamp}]" + (" and a 1–2 line TL;DR of the reply" if needs_tldr(text) else "")
    print(json.dumps({
        "decision": "block",
        "reason": f"The reply that ends this turn {' and '.join(problems)}. Do not repeat the reply: "
                  f"send one short message with only {missing}.",
    }))
    return 0


if __name__ == "__main__":
    sys.exit(main())
