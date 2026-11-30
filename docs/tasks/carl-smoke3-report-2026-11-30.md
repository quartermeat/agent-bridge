# Carl v0.44.0 Worker Behavior Review

**Version:** 0.44.0 (Source: `VERSION`)

**Previous Failure (v0.42.0):**
In the previous smoke review (`docs/tasks/carl-smoke2-review-2026-11-30.md`), Carl v0.42.0 failed to provide the requested report v2 YAML format and omitted source paths. It also attempted an unauthorized `run_command` despite the `avoid: [commands]` constraint.

**New Prevention/Repair Behavior:**
1. **Tool Schema Filtering:** According to `docs/OLLAMA-HARNESS.md`, for `task: v1` jobs with `avoid: [commands]`, Carl now omits `run_command` from the tool schema sent to the model. If the model attempts it, Carl returns an error (`error: run_command forbidden by task v1 avoid`) before execution.
2. **Report Repair Loop:** `docs/OLLAMA-HARNESS.md` specifies that if the first response has invalid report formatting, Carl makes exactly one additional tool-free request (`report_repair` event) with a formatting reminder.

**Remaining Limitation:**
The report repair mechanism is "tool-free" (`docs/OLLAMA-HARNESS.md`). If a model's failure to format the report is caused by a lack of information that can only be retrieved via a tool (e.g., a missing file path that needs to be verified), the retry will fail because the model cannot use tools to fix the underlying data gap.

**Follow-up:**
Implement a "retry with tools" option for specific error categories, or allow a limited number of tool calls during a `report_repair` if the model's error is identified as data-related rather than purely structural.
