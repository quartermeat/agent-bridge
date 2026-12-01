# Carl gpt coder smoke review

Job `20261130T235624-3548419` was a v0.48.0 Carl coder job on already loaded `gpt-oss:20b`. It completed in 14,892 ms, with 9,865 input and 1,722 output tokens, six model requests, five successful file/search tool calls, zero delegation attempts, zero report repairs, and zero skipped event/summary log lines. It wrote only its owned report document and returned a valid report v2 final message. The coordinator inspected its result, diff, and `carl perf` output.

The report was not fully accurate: it said the timer was still awaiting approval even though a separate host worker had activated it, and one relative link was wrong. The coordinator corrected those two statements and replaced a premature reliability claim before integrating the document. This smoke supports fast completion and role compliance on a small document task; it does not establish coding quality or long-running reliability.

For interactive gpt turns in session `local-harness-gpt-oss-20b-3527127-1`, the first five completed turns took 17,227, 7,310, 1,975, 931, and 461 ms. Earlier brief gemma4 turns often took 40–57 seconds, but prompts differ, so this is an observed speed change rather than a controlled model benchmark.
