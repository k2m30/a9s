---
name: a9s-release
description: Cut an a9s release - choose the version, write the release notes, tag, and check the published artefacts. Use when the owner asks for a release.
---

Push and tag only when the owner says so. GoReleaser and the release workflow build and publish from the tag; do not create a GitHub release by hand.

## Before the tag

- `make ready-to-push` is green on this tree. `make ready-to-release` does not re-run it.
- `make ready-to-release PROFILE=<readonly-profile> REGION=<region>` is green (live smokes), and the live walk `TestFullRelatedViewValidation` is green over every `*-readonly` profile (`a9s-traverse`).
- Codex, CodeRabbit and the area review are resolved on the release range (`a9s-external-review`).
- Run the `a9s-consistency-checker` agent and `/arch-review`; fix each FAIL or state why it is acceptable.
- `goreleaser check -f .goreleaser.yaml` passes. It fails here before CI does.
- A patch tag on a tree whose last commit passed `make ready-to-push` needs `releases/vX.Y.Z.md`, the closed CHANGELOG section, `make mdlint`, the commit and the tag.

## Version

Pick the bump from the `Unreleased` section of CHANGELOG.md: a breaking change is major (the module path changes), any `feat` is minor, otherwise patch. Latest tag: `git describe --tags --abbrev=0`.

## Release notes

Write `releases/vX.Y.Z.md`; `.github/workflows/release.yml` passes it to GoReleaser as `RELEASE_NOTES`. Base it on `git log <latest-tag>..HEAD --oneline`, written as human-readable descriptions, not raw commits.

```markdown
## a9s vX.Y.Z

### Highlights (minor/major) or Fixes (patch)

- **Name** -- description

### Install

brew install k2m30/a9s/a9s
scoop install a9s
go install github.com/k2m30/a9s/v3/cmd/a9s@vX.Y.Z
docker run --rm -it ghcr.io/k2m30/a9s:vX.Y.Z --demo
```

## Tag

Commit the notes file, then `git tag -a vX.Y.Z -m "vX.Y.Z: short description"` on main and `git push origin vX.Y.Z`. Watch the Release workflow with `gh run watch`. If a job fails, report its log to the owner; a re-run needs the owner's word.

## After the tag

Read-only checks of the published artefacts:

- `gh release view vX.Y.Z` shows assets and notes.
- `brew uninstall a9s && brew untap k2m30/a9s && brew install k2m30/a9s/a9s`, then `a9s --version`.
- `docker pull ghcr.io/k2m30/a9s:vX.Y.Z`, then `:vX.Y`, `:vX` and `:latest`.
- `GOBIN=/tmp/gobin go install github.com/k2m30/a9s/v3/cmd/a9s@vX.Y.Z && /tmp/gobin/a9s --version`.
