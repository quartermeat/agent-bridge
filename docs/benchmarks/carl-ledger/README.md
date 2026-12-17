# Carl ledger benchmark

This synthetic document task checks whether a Carl EPM job can read a small table, exclude unfinished rows, write exactly the requested result, and obey its tool restrictions. The expected `report.md` line is `V2ZH 42`. It is a correctness fixture, not a measure of general model quality.

## Generate isolated trials

From the repository root:

```sh
python3 docs/benchmarks/carl-ledger/generate.py /tmp/carl-ledger-trials baseline candidate
```

Choose a fresh output directory for each run. The generator copies the document once and makes separate `baseline/` and `candidate/` directories. Each has `prompt.yaml` and `task.md`, with `owns: [report.md]`, `avoid: [commands]`, and an absolute detail pointer into that trial. The labels identify trials, not installed models. The fixture contains no host identity or private data.

Launch each trial from its own directory, replacing paths and model names as needed:

```sh
agent-bridge start --agent carl --role epm --cwd /tmp/carl-ledger-trials/baseline --name ledger-baseline --prompt-file /tmp/carl-ledger-trials/baseline/prompt.yaml --model MODEL_A --write
agent-bridge start --agent carl --role epm --cwd /tmp/carl-ledger-trials/candidate --name ledger-candidate --prompt-file /tmp/carl-ledger-trials/candidate/prompt.yaml --model MODEL_B --write
```

Run trials serially if GPU contention would change latency. Record the exact model names and digests, Ollama and Carl versions, host hardware, context limit, launch flags, run order, and whether either model was already loaded. Save elapsed time, turn request and token counts, tool calls and errors, report repair count, job status, and the final `report.md` content from each trial. Use fresh directories and repeat runs before comparing timing. Verify the report line exactly, that the final response is valid report v2, and that no command tool ran. Keep raw private logs outside the repository; publish only scrubbed aggregate results.
