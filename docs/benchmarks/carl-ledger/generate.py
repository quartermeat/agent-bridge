#!/usr/bin/env python3
"""Create separate, unpopulated Carl task-v1 ledger trials."""

import argparse
import json
import re
from pathlib import Path


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path, help="new trial root directory")
    parser.add_argument("labels", nargs="+", help="trial directory names")
    args = parser.parse_args()
    if len(set(args.labels)) != len(args.labels) or any(
        re.fullmatch(r"[A-Za-z0-9_-]+", label) is None for label in args.labels
    ):
        parser.error("labels must be unique and contain only letters, digits, _ or -")

    root = args.output.resolve()
    root.mkdir(parents=True, exist_ok=False)
    ledger = root / "ledger.md"
    ledger.write_bytes((Path(__file__).parent / "ledger.md").read_bytes())
    for label in args.labels:
        trial = root / label
        trial.mkdir()
        report = trial / "report.md"
        task = trial / "task.md"
        task.write_text(
            "Role: EPM\n"
            f"Use file tools to read {ledger}. Consider only done rows. "
            f"Write exactly one line in {report} with the longest completed "
            "machine's receipt, a space, and the total minutes for all "
            "completed rows. No code or shell. Your final message must be "
            "exactly this YAML format within 50 words:\n"
            "report: v2\n"
            "status: done | partial | blocked | failed\n"
            "summary: one sentence\n"
            "checks: pass | fail | partial | none\n"
            f"detail: {json.dumps(str(report))}\n"
        )
        (trial / "prompt.yaml").write_text(
            "task: v1\n"
            "goal: Reconcile the completed machine ledger.\n"
            "owns: [report.md]\n"
            "avoid: [commands]\n"
            "checks: [ledger reconciliation]\n"
            f"detail: {json.dumps(str(task))}\n"
        )
    print(root)


if __name__ == "__main__":
    main()
