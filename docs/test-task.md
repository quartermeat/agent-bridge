> **Draft example.** Replace the illustrative paths and checks before use.

# Test Task: Carl Worker Workflow Validation

task: v1
goal: add a docblock to /path/to/agent-bridge/models.go explaining the role
owns: [/path/to/agent-bridge/docs/test-task.md]
avoid: []
checks: [cat /path/to/agent-bridge/docs/test-task.md | grep -c "Carl"]
context: []
complexity: quick
detail: /path/to/agent-bridge/docs/test-task.md
