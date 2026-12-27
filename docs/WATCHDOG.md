> **Draft.** This hardware example is unverified. The script runs once, checks installed models and may download missing models. Use `ollama ps` to check residency. It does not schedule itself or read configuration.

# Watchdog Guide

Run `watchdog.sh` periodically to:
1. Check that `qwen3.5:9b` (EPM) and `qwen2.5-coder:14b` (Carl worker) are installed
2. Check for an installed `qwen3.8:27b`
3. Check GPU memory headroom (~5GB minimum)

Install with:
```bash
chmod +x ~/work/agent-bridge/watchdog.sh
./watchdog.sh
```
