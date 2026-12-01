# Steinberger recovery docs version report

Status: done

Changed `VERSION` from `0.50.0` to `0.50.1` for the Carl project patch release. No commit or tag was created.

Checks:
- `git diff --check`: passed (exit 0, no output).
- `cat VERSION`: `0.50.1`.
- `git diff -- VERSION`: one-line change from `0.50.0` to `0.50.1`.
- `git status --short`: `M VERSION` and this untracked report file; no other paths changed.

Open items: none.
