> **Draft.** This hardware example is unverified. The script runs once, checks installed models and may download missing models. Use `ollama ps` to check residency. It does not schedule itself or read configuration.

# Agent Bridge Deployment Guide

## Overview

This draft targets a shared Ollama daemon with `qwen3.5:9b` (EPM) and `qwen2.5-coder:14b` (Carl worker).

## Quick Start

```bash
# Pull models (run once or after major update)
ollama pull qwen3.5:9b && ollama pull qwen2.5-coder:14b

# Run watchdog
./watchdog.sh

# Verify health
ollama ps && nvidia-smi --query-gpu=index,memory.free --format=csv,noheader,nounits | tr ',' '\n' | tail -1
```

## Configuration

Proposed fields for `~/.ollama/config.json`

- `models.EPM_orchestrator.name` → current EPM model
- `models.Carl_worker.name` → current Carl worker model
- Add `num_ctx=8192`, `keep_alive=-1` per-model flags when creating modelfiles

## Watchdog Script

Each invocation checks memory on the last GPU listed and then looks for both model names in the local inventory.

## Hardware Adaptation

Replace `ollama serve` arguments or use `OLLAMA_MEMORY_FRACTION` when GPUs change. For multi-GPU systems, run separate Ollama daemons per GPU and adjust `OLLAMA_HOST` paths.

## Model Updates

The current draft uses hardcoded model names. Update them in the script when changing models.
