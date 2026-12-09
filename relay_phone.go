package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
)

// SourceID identifies the authenticated transport delivery even when a request
// lacks an envelope. RequestID and OpID, when present, come from admission.
type relayPhoneReceipt struct {
	Kind      string `json:"kind"`
	Transport string `json:"transport"`
	SourceID  string `json:"source_id"`
	phoneLaunchReceipt
}

var legacyPhoneLaunch = regexp.MustCompile(`(?im)^[ \t]*(?:[-*]\s+)?(?:request:\s*)?(?:(?:please|can you|could you|would you)\s+)*(?:agent-bridge\s+(?:start|request)\b|(?:start|spawn|launch|commission|dispatch|run|ask|have)\s+(?:(?:a|an|the|local|pc|read-only)\s+)*(?:carl|epm|job|worker|codex|claude|ollama|agent)\b)`)

func relayPhoneDispatch(transport, source string, body []byte) (*relayPhoneReceipt, error) {
	receipt, handled, err := phoneLaunch(body)
	if !handled {
		// Free-form text is only classified for feedback. It never enters a
		// model, command parser or worker dispatcher.
		if !legacyPhoneLaunch.Match(body) {
			return nil, nil
		}
		receipt = phoneLaunchReceipt{Reason: "unsigned"}
	}
	return &relayPhoneReceipt{Kind: "phone-launch-receipt-v1", Transport: transport, SourceID: source, phoneLaunchReceipt: receipt}, err
}

func relayPhoneQueue(peer string, receipt relayPhoneReceipt) string {
	key := "phone-launch-receipt-v1\x00" + receipt.Transport + "\x00" + receipt.SourceID
	// Temporary local failures are retryable and must never displace a later
	// successful outcome on the same delivery.
	if receipt.Reason == "store_error" || receipt.Reason == "launch_failed" {
		key += "\x00" + receipt.Reason
	}
	digest := sha256.Sum256([]byte(key))
	id := fmt.Sprintf("%x-%x-%x-%x-%x", digest[:4], digest[4:6], digest[6:8], digest[8:10], digest[10:16])
	body, err := json.Marshal(receipt)
	if err != nil {
		return "state_error"
	}
	_, code := pipeExecuteLocal(peer, "pc", pipeRequest{Op: "send", ID: id, Body: string(body)})
	return code
}
