#!/usr/bin/env python3
"""PreToolUse guard for rules that prose did not hold.

- Agent: every call names its model, chosen per task (owner's global CLAUDE.md).
- Bash: no `git stash` (one stash stack is shared by every worktree of the
  repository, so a pop can take another task's changes) and no `git add -A` /
  `git add .` (stages files that are not part of the change); stage named paths.
"""
import json
import re
import sys

STASH = re.compile(
    r"(^|[\s;&|(])git(\s+-C\s+\S+)?\s+stash"
    r"(\s*$|\s*[;&|)]|\s+(push|save|pop|apply|drop|clear|branch|create|store|-)\S*)"
)
ADD_ALL = re.compile(r"(^|[\s;&|(])git(\s+-C\s+\S+)?\s+add\s+(-A\b|--all\b|\.(\s|$))")


def refuse(reason: str) -> int:
    print(reason, file=sys.stderr)
    return 2


def main() -> int:
    data = json.load(sys.stdin)
    tool = data.get("tool_name")
    args = data.get("tool_input") or {}
    if tool == "Agent" and not args.get("model"):
        return refuse("Refused: pass an explicit `model` for this agent, the least capable one "
                      "that can do the task well and not above the session's model.")
    if tool == "Bash":
        command = args.get("command", "")
        if "<<" in command:
            command = command.split("\n", 1)[0]
        if STASH.search(command):
            return refuse("Refused: no `git stash` — every worktree shares one stash stack. "
                          "Save a diff to a file (`git diff > file.patch`) instead.")
        if ADD_ALL.search(command):
            return refuse("Refused: stage named paths, not `git add -A` / `git add .`.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
