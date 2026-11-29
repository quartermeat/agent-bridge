# Carl EPM worker smoke review

Bridge job `20261129T211101-2469231` ran as Carl EPM in an isolated worktree with model `gemma4:26b` after both user binaries were updated. The job ended `completed` and wrote the requested Markdown report. `carl perf --session 20261129T211101-2469231` correlated one completed turn, four model requests, three tool calls, 5,056 input tokens, 660 output tokens, and 51.3 seconds elapsed. Both private log sources were `ok` with no skipped lines.

The job did not fully meet its task: it called `run_command` (`ls VERSION`) despite the explicit no-command rule; the audit marked `epm_violation: true`. It then used `read_file` and `write_file`. Its report stated version 0.35.1, but omitted the requested file path and rationale, and its final response was plain prose rather than report v2 YAML.

Next reliability task: enforce no-command and document-only scope in Carl EPM jobs when the task demands it, and validate worker result format/content before marking a task successful. Retest against the same bounded task and compare `carl perf` metrics. The logs demonstrate cross-launch observability; they do not yet establish Carl as a reliable EPM worker.
