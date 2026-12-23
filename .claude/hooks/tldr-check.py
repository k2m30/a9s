#!/usr/bin/env python3
"""Stop hook: a reply longer than five sentences opens with a TL;DR line, as the
owner's global CLAUDE.md asks.

On a miss it asks for one short message with only the TL;DR, so the reply is
not sent twice. The [hh:mm:ss] stamp is added on screen by the user-level MessageDisplay hook.
"""
import json
import re
import sys

SENTENCE_END = re.compile(r"[.!?…](?=\s|$)")
CODE_BLOCK = re.compile(r"```.*?```", re.S)
LEADING_STAMP = re.compile(r"^\s*\[\d{2}:\d{2}:\d{2}\]\s*")
MAX_SENTENCES = 5


def needs_tldr(text: str) -> bool:
    prose = CODE_BLOCK.sub("", text)
    if len(SENTENCE_END.findall(prose)) <= MAX_SENTENCES:
        return False
    head = "\n".join(LEADING_STAMP.sub("", prose).strip().splitlines()[:2])
    return "TL;DR" not in head


def main() -> int:
    data = json.load(sys.stdin)
    if data.get("hook_event_name") != "Stop" or data.get("stop_hook_active"):
        return 0
    if not needs_tldr(data.get("last_assistant_message") or ""):
        return 0
    print(json.dumps({
        "decision": "block",
        "reason": "The reply that ends this turn is longer than five sentences and does not open "
                  "with a TL;DR line. Do not repeat the reply: send one short message with only a "
                  "1–2 line TL;DR of it.",
    }))
    return 0


if __name__ == "__main__":
    sys.exit(main())
