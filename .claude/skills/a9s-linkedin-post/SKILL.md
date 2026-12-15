---
name: a9s-linkedin-post
description: Make the next LinkedIn post from docs/demos/social/linkedin-content-plan.md — post text, VHS tape, ffmpeg captions, final MP4.
disable-model-invocation: true
---

One invocation makes one post in `docs/demos/social/NN-slug/`: `post.md`, `demo.tape`, `add-overlays.sh`, `final.mp4`. `docs/demos/social/` is gitignored; the post exists only on this machine. The newest numbered folder is the reference for every file format.

Needs `vhs` and `ffmpeg-full` (`brew install vhs ffmpeg-full`).

## 1. Topic and theme

- The next topic is the first one in `linkedin-content-plan.md` without a folder. `NN` is zero-padded; the slug is the title in lower case, hyphenated, without punctuation, at most 40 characters.
- Pick one of the themes in `internal/tui/styles/themes/` at random. Write `theme: <name>.yaml` to `/tmp/a9s-linkedin/config.yaml` and launch the app with `A9S_CONFIG_FOLDER=/tmp/a9s-linkedin`, so the operator's own `~/.a9s/config.yaml` is not changed.
- In the tape, `Set Theme` is `"Builtin Dark"` or `"Builtin Light"` to match the a9s theme. It only colours the terminal around the app. Name the a9s theme in a `# Theme:` comment.

## 2. Check the path before you record

Write a throwaway `tests/integration/local_repro_linkedin_test.go` (build tag `integration`) that replays every keystroke of the planned video with `fullIntegrationNewDemoScenario(t)`, `OpenList`, `Press`, `ExpectCurrentListType`, `ExpectNoAPIError`, and logs `currentListResources` to a file in /tmp. Run it with `go test -tags integration ./tests/integration/ -run TestLinkedInPostScenario -count=1 -v`.

Take every row index for `Down`/`Up` from that log; the list order is not the fixture order. If a list is empty or a child view does not open, fix the fixture in `core/demo/fixtures/` first. Delete the test before you commit.

## 3. post.md

- 4–10 sentences, one engineer to another. Start from the operator's problem; name a9s once, mid-post.
- No marketing words (revolutionize, seamlessly, unlock, empower, leverage), no "excited to announce", no "check it out".
- End with `brew install k2m30/a9s/a9s`, `a9s --demo`, `https://github.com/k2m30/a9s` and one hashtag line.
- Then a caption table (start, end, description, key hint). The last caption is the end card: `github.com/k2m30/a9s` / `brew install k2m30/a9s/a9s`, 3–4 s.

## 4. demo.tape and add-overlays.sh

- 1080×1080, the same header as the reference post. The launch is hidden: `Hide`, `Type "A9S_CONFIG_FOLDER=/tmp/a9s-linkedin ./a9s --demo"`, `Enter`, `Sleep 1s`, `Show`.
- 20–50 s. Typed commands use `Type@300ms` and `Sleep 1s` before `Enter`; navigation uses `Down@400ms N`. End on a clean screen with `Sleep` for the end card.
- Keep a timing trace comment in the tape: `Sleep Xs` adds X, `Key@D N` adds N×D, `Type@D "t"` adds len(t)×D. The overlay times come from that trace.
- Captions in ffmpeg: no Unicode arrows or symbols (empty boxes), `--` for a dash, colons escaped as `\:`.
- Key behaviour is in `docs/shared/keybindings.md`. The related panel opens with the detail view; `r` closes it.

## 5. Render

`make build`, `vhs docs/demos/social/NN-slug/demo.tape`, `bash docs/demos/social/NN-slug/add-overlays.sh`, watch `final.mp4`, delete `demo.mp4`. Report the folder, the theme, the file size and the next topic.
