#!/usr/bin/env python3
"""MessageDisplay hook: shows the local [hh:mm:ss] before every assistant message.

It runs on each streamed batch and prefixes only the first one (index 0). The
change is display-only: the transcript and the model keep the original text.
"""
import datetime
import json
import sys


def main() -> int:
    data = json.load(sys.stdin)
    delta = data.get("delta", "")
    if data.get("index") == 0:
        delta = f"[{datetime.datetime.now().strftime('%H:%M:%S')}] {delta}"
    print(json.dumps({"hookSpecificOutput": {"hookEventName": "MessageDisplay", "displayContent": delta}}))
    return 0


if __name__ == "__main__":
    sys.exit(main())
