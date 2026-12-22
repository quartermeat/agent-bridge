package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// jobModelHost routes a managed Carl job by its exact profile model.
// Transient workers may lack their launcher's environment. Keep the optional
// mapping local to the user and restrict configured destinations to loopback.
func jobModelHost(model string) (base string, contextLimit int, err error) {
	base, err = ollamaBase()
	if err != nil || strings.TrimSpace(os.Getenv("OLLAMA_HOST")) != "" {
		return base, 0, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return base, 0, nil
	}
	data, err := os.ReadFile(filepath.Join(home, ".config", "agent-bridge", "model-hosts.json"))
	if os.IsNotExist(err) {
		return base, 0, nil
	}
	if err != nil {
		return "", 0, err
	}
	var hosts map[string]struct {
		Port         uint16 `json:"port"`
		ContextLimit *int   `json:"context_limit"`
	}
	if err := json.Unmarshal(data, &hosts); err != nil {
		return "", 0, fmt.Errorf("model-hosts.json: %w", err)
	}
	host, ok := hosts[model]
	if !ok {
		return base, 0, nil
	}
	if host.Port == 0 {
		return "", 0, fmt.Errorf("model-hosts.json: expected port 1–65535 for %q", model)
	}
	if host.ContextLimit != nil {
		contextLimit, err = parseHarnessContextLimit(strconv.Itoa(*host.ContextLimit))
		if err != nil {
			return "", 0, fmt.Errorf("model-hosts.json: %w", err)
		}
	}
	return fmt.Sprintf("http://127.0.0.1:%d", host.Port), contextLimit, nil
}
