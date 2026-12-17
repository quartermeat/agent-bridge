package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// phoneCarlRun is constructed by the trusted phone-job host after signature
// admission. Prompts and callbacks must never be populated from model text.
// Each callback owns its own durable IDs, scope checks, and outcome verification.
type phoneCarlRun struct {
	Base, Model, JobID string
	Profile            string
	System, User       string
	Tools              map[string]func(context.Context) (string, error)
}

const (
	phoneCarlCoderProfile  = "carl-epm-coder-v1"
	phoneCarlReaderProfile = "relay-reader-v1"
	phoneCarlTurns         = 12
	phoneCarlResultLimit   = 16 << 10
)

var phoneCarlAllowed = map[string]map[string]bool{
	phoneCarlCoderProfile: {
		"start_one_coder": true, "wait_for_coder": true,
		"read_coder_result": true, "send_phone_status": true,
	},
	phoneCarlReaderProfile: {"read_relay": true, "read_pipe": true},
}

// runPhoneCarl is the entire model-facing adapter. It has no path to the
// harnessSession dispatcher, command tools, chat history, or configuration.
// A zero-argument call may omit arguments or encode them as {} only. The host
// supplies exact callbacks; no callback accepts model-selected parameters.
func runPhoneCarl(ctx context.Context, run phoneCarlRun) (string, TokenUsage, error) {
	var usage TokenUsage
	allowed, ok := phoneCarlAllowed[run.Profile]
	if !ok || run.Base == "" || run.Model == "" || run.JobID == "" || run.System == "" || run.User == "" {
		return "", usage, errors.New("invalid phone Carl run")
	}
	for name, callback := range run.Tools {
		if !allowed[name] || callback == nil {
			return "", usage, fmt.Errorf("phone Carl tool unavailable: %s", name)
		}
	}
	tools := make([]map[string]any, 0, len(run.Tools))
	// Stable order makes the request and tests reproducible.
	for _, name := range []string{"start_one_coder", "wait_for_coder", "read_coder_result", "send_phone_status", "read_relay", "read_pipe"} {
		if _, ok := run.Tools[name]; ok {
			tools = append(tools, map[string]any{"type": "function", "function": map[string]any{
				"name": name, "description": "Invoke the host's fixed, zero-argument " + name + " operation.",
				"parameters": map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
			}})
		}
	}
	messages := []harnessMessage{{Role: "system", Content: run.System}, {Role: "user", Content: run.User}}
	startedCoder := false
	for turn := 0; turn < phoneCarlTurns; turn++ {
		if err := ctx.Err(); err != nil {
			return "", usage, err
		}
		request := map[string]any{"model": run.Model, "messages": messages, "stream": false, "tools": tools}
		body, err := json.Marshal(request)
		if err != nil {
			return "", usage, err
		}
		// Ollama is shared with the ordinary harness, but this loop never uses
		// that harness's permissions or dispatch function.
		unlock, err := acquireInference(ctx, "epm")
		if err != nil {
			return "", usage, err
		}
		resp, err := ollamaRequest(ctx, http.MethodPost, "/api/chat", run.Base, bytes.NewReader(body))
		if err != nil {
			unlock()
			return "", usage, err
		}
		if resp.StatusCode/100 != 2 {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			unlock()
			return "", usage, fmt.Errorf("Ollama HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
		}
		var reply struct {
			Message         harnessMessage `json:"message"`
			PromptEvalCount int64          `json:"prompt_eval_count"`
			EvalCount       int64          `json:"eval_count"`
			Error           string         `json:"error"`
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&reply)
		resp.Body.Close()
		unlock()
		if err != nil {
			return "", usage, fmt.Errorf("invalid Ollama response: %w", err)
		}
		if reply.Error != "" {
			return "", usage, errors.New(reply.Error)
		}
		usage.Input += reply.PromptEvalCount
		usage.Output += reply.EvalCount
		if len(reply.Message.ToolCalls) == 0 {
			if strings.TrimSpace(reply.Message.Content) == "" {
				return "", usage, errors.New("Carl returned no summary")
			}
			return reply.Message.Content, usage, nil
		}
		// Validate the full batch first. A mixed valid/invalid batch cannot
		// produce partial host effects.
		startsInBatch := 0
		for _, call := range reply.Message.ToolCalls {
			if !allowed[call.Function.Name] || run.Tools[call.Function.Name] == nil || !phoneCarlNoArgs(call.Function.Arguments) {
				return "", usage, fmt.Errorf("phone Carl rejected tool call: %s", call.Function.Name)
			}
			if call.Function.Name == "start_one_coder" {
				startsInBatch++
			}
		}
		if startedCoder && startsInBatch > 0 || startsInBatch > 1 {
			return "", usage, errors.New("phone Carl rejected repeated coder start")
		}
		messages = append(messages, reply.Message)
		for _, call := range reply.Message.ToolCalls {
			if call.Function.Name == "start_one_coder" {
				startedCoder = true
			}
			result, err := run.Tools[call.Function.Name](ctx)
			if err != nil {
				return "", usage, fmt.Errorf("%s: %w", call.Function.Name, err)
			}
			if len(result) > phoneCarlResultLimit {
				return "", usage, fmt.Errorf("%s result exceeds limit", call.Function.Name)
			}
			messages = append(messages, harnessMessage{Role: "tool", ToolName: call.Function.Name, Content: result})
		}
	}
	return "", usage, errors.New("phone Carl turn limit reached")
}

func phoneCarlNoArgs(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return true
	}
	var fields map[string]json.RawMessage
	return json.Unmarshal(raw, &fields) == nil && fields != nil && len(fields) == 0
}
