#!/usr/bin/env bash
# Draft one-shot inventory check. Missing models trigger a download.
set -euo pipefail

Ollama="ollama"
GPUFreeMiB=5120

echo "=== Carl Watchdog ==="
check_gpu() {
    free=$(nvidia-smi --query-gpu=index,memory.free --format=csv,noheader,nounits | tr ',' '\n' | tail -1 || echo 0)
    if (( free < GPUFreeMiB )); then
        echo "CRITICAL: GPU only has $free MiB free, need at least ${GPUFreeMiB}."
        return 1
    fi
    echo "OK: GPU headroom adequate ($free MiB free)."
    return 0
}

check_models() {
    for model in qwen3.5:9b qwen2.5-coder:14b; do
        if ! $Ollama list 2>/dev/null | grep -q "^${model}"; then
            echo "CRITICAL: Model $model is not installed! Pulling..."
            $Ollama pull "$model" 2>&1 >/dev/null || { echo "Failed to pull $model"; exit 1; }
        fi
    done

    # Verify qwen3.8:27b is NOT installed (optional escalation)
    if $Ollama list 2>/dev/null | grep -q "^qwen3\.8:27b[[:space:]]"; then
        echo "WARNING: qwen3.8:27b is installed—this should only happen for explicit escalation."
    fi

    echo "Model inventory check complete."
    return 0
}

check_gpu || exit 1
check_models || exit 1
