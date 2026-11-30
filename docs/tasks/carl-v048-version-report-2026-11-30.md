# Carl v0.48.0 version preparation

Status: done.

Changed file: `VERSION`, from `0.47.0` to `0.48.0` (one trailing newline; 7 bytes).

Baseline: worktree HEAD and `main` both resolve to `d40c215`. `v0.47.0` is an annotated tag pointing to `d40c215`.

## Checks

- `cat VERSION`: pass; output `0.48.0`.
- `git diff --check`: pass; no output.
- `git diff -- VERSION`: pass; only `-0.47.0` and `+0.48.0`.
- `git status --short`: pass; `VERSION` modified and this report added.

Open items: none. No commit or tag created.
