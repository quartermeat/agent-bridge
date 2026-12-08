"""Run once as the workstation owner with python3 docs/tasks/retire-observability-fallback.py."""
import json
import os
import subprocess
import tempfile
from datetime import datetime, timezone
from pathlib import Path

jobs = Path.home() / ".local/state/agent-bridge/jobs"
stale_id = "20261129T205240-2359506"
retry_id = "20261129T205257-2360514"
record = jobs / stale_id / "job.json"
original = record.read_bytes()
job = json.loads(original)
retry = json.loads((jobs / retry_id / "job.json").read_bytes())
reason = f"Superseded by completed retry {retry_id}. See AB-027 and v0.35.0."

if job.get("status") == "stopped" and job.get("error") == reason:
    raise SystemExit(0)
if not (
    job["id"] == stale_id and job["status"] == "queued"
    and job["launcher"] == "systemd" and not job.get("worker_pid") and not job.get("codex_pid")
    and retry["id"] == retry_id and retry["status"] == "completed"
    and job["name"] == retry["name"] == "carl-observability-fallback"
    and job["fallback_for"] == retry["fallback_for"] == "20261129T202515-2246806"
):
    raise SystemExit("Unexpected job or retry state")
unit = subprocess.run(
    ["systemctl", "--user", "show", f"agent-bridge-{stale_id}.service",
     "-p", "LoadState", "-p", "ActiveState", "-p", "MainPID"],
    capture_output=True, text=True,
)
if set(unit.stdout.splitlines()) != {"LoadState=not-found", "ActiveState=inactive", "MainPID=0"}:
    raise SystemExit("Could not verify the launcher unit is absent")

os.umask(0o077)
backup = record.with_name("job.before-retirement.json")
try:
    with backup.open("xb") as out:
        out.write(original)
except FileExistsError:
    if backup.read_bytes() != original:
        raise SystemExit("Backup differs from the original")

job.update(status="stopped", error=reason, updated_at=datetime.now(timezone.utc).isoformat())
with tempfile.NamedTemporaryFile(dir=record.parent, delete=False) as temp:
    temp.write((json.dumps(job, indent=2) + "\n").encode())
stage = Path(temp.name)
try:
    if record.read_bytes() != original:
        raise SystemExit("Job changed during verification")
    stage.replace(record)
finally:
    stage.unlink(missing_ok=True)
