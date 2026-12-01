# Carl v0.49.0 version report

Status: done.

## Preconditions

- `git rev-parse HEAD`: `eab74db1fe33249f0e427b81e62c78d5c8650394`
- `git rev-parse main`: `eab74db1fe33249f0e427b81e62c78d5c8650394`
- `git cat-file -t v0.48.0`: `tag`
- `git rev-parse v0.48.0^{}`: `eab74db1fe33249f0e427b81e62c78d5c8650394`
- Initial `cat VERSION`: `0.48.0`
- Initial `git status --short`: empty

## Changed files

- `VERSION`: changed from `0.48.0` to `0.49.0` with one trailing newline.
- `docs/tasks/carl-v049-version-report-2026-11-30.md`: this report.

## Checks

- `cat VERSION`: `0.49.0`
- `git diff --check`: passed, no output.
- `git diff -- VERSION`: one-line replacement of `0.48.0` with `0.49.0`.
- `git status --short`: ` M VERSION` and `?? docs/tasks/carl-v049-version-report-2026-11-30.md`.

Open items: none. No commit or tag created.
