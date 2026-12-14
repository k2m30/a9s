---
name: a9s-demo-gif
description: Record and caption the a9s demo GIF (docs/demos/demo.gif) with VHS and ffmpeg.
disable-model-invocation: true
---

The scenario lives in `docs/demos/demo.tape` (keystrokes and timing) and `docs/demos/demo-scenario.md` (what each act shows). Captions live in `docs/demos/add-overlays.sh`.

Needs `vhs` and `ffmpeg-full` (`brew install vhs ffmpeg-full`; ffmpeg-full is keg-only and is the only build with `drawtext`).

1. `make build`
2. `vhs docs/demos/demo.tape` → `docs/demos/demo-raw.gif`
3. `bash docs/demos/add-overlays.sh` → `docs/demos/demo.gif`
4. Delete `docs/demos/demo-raw.gif`; it is never committed.
5. Open the GIF and check that each caption matches what is on screen.

## Caption timing

Every edit to the tape shifts every later caption. Recompute the timing trace in the header of `add-overlays.sh` from the tape, line by line:

- `Sleep Xs` adds X.
- `Key@D N` adds N×D (`Down@300ms 3` = 0.9 s).
- `Type@D "text"` adds len(text)×D; plain `Type` uses the tape's `TypingSpeed`.
- `Enter`, `Tab`, single keys: about 0.05 s.

Multi-character input (`/web`, `:s3`) uses `Type@200ms` or slower and a `Sleep 1s` before `Enter`, so the viewer can read it.

## ffmpeg text

- No Unicode arrows or symbols: they render as empty boxes. Write `Up / Down`, `|`, `--`.
- Escape colons: `\:s3`.
- Font: `/System/Library/Fonts/Supplemental/Arial Unicode.ttf`. Binary: `/opt/homebrew/opt/ffmpeg-full/bin/ffmpeg`.

## The app on camera

- The related panel opens with the detail view; `r` closes it. Use `Tab` to focus it.
- The GIF starts and ends on the main menu so that it loops.
