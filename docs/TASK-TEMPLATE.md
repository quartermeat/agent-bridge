> **Draft example.** Replace the illustrative paths and checks before use.

# Task Template (EPM → Carl Worker)

```yaml
task: v1
goal: one sentence of the work being done
owns: [/absolute/path/to/file.ext, ...]
avoid: [/absolute/path/to/file.ext, ...]
checks: [command-to-run && expected-status, ...]
context: [path/to/relevant.md, ...]  # need-to-know only
complexity: quick | std | deep  # optional; agent scores when absent
detail: /absolute/path/to/detail.md  # holds full spec and report instructions
```

## Detail File Requirements (must name `Role: coding worker`)
- Owned paths list exactly what the worker may edit.
- Constraints summarize scope, forbidden ops, and external interfaces.
- Acceptance criteria are check commands or tests that verify completion.
- Report spec points to a path for v2 YAML with status/summary/checks/detail.

## Default for tasks without extra context
- `context: []`
