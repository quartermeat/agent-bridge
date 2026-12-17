# Carl model comparison, December 16, 2026

Qwen3.6 27B was the only model to deliver both the exact ledger file and a valid Agent Bridge final response. It was selected for the interactive picker on the test workstation.

| Ollama tag | Local digest prefix | Final ledger file | Bridge job | Turn time | Model requests | Tool calls / errors |
| --- | --- | --- | --- | ---: | ---: | ---: |
| `gpt-oss:20b` | `f38aa0c53da5` | Missing | Failed final report validation | 257 s | 8 | 6 / 1 |
| `qwen3.5:9b` | `56671c2ab938` | Overwrote the correct answer with its status report | Completed | 531 s | 6 | 5 / 0 |
| `qwen3.6:27b` | `bcbdbd4bcf86` | Exactly `V2ZH 42` | Completed | 137 s | 4 | 5 / 1 |

The models ran once each in table order through the installed Carl bridge job interface on an RTX 3090 Ti with 24 GiB VRAM, 32 GiB system memory, Ollama 0.33.3, and a 32,768-token context. Each received its own writable report path, the same five data rows, and a task envelope excluding shell commands. The baseline was resident at initial inspection. Both candidates were freshly downloaded. Other model loads occurred during the trials, so these elapsed times include host contention and cannot establish a general speed ranking.

Qwen3.6 27B recovered from a failed file lookup and produced the required artifact. Ollama reported all 66 model layers offloaded to GPU. Qwen3.5 9B initially wrote the right line, then replaced it. The bridge accepted its final status report. Scoring used the file contents after job completion. This single fixture measures one document workflow. Concurrent gameplay and long interactive conversations were untested.

[Run the synthetic ledger trial](README.md).
