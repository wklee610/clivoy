package provider

import (
	"encoding/json"
	"strings"

	"github.com/wklee610/clivoy/internal/engine"
)

// Apply per-session overrides without editing the account's settings. An empty
// agentMode requests the default review mode even on hosts that support auto.
const agySettings = `{"agentMode":"","toolPermission":"request-review","allowNonWorkspaceAccess":false,"permissions":{"deny":["read_file(*)","write_file(*)","command(*)","read_url(*)","execute_url(*)","mcp(*)"]}}`

// Antigravity streams one user turn as init, step updates and a terminal
// result. Tool output, checkpoint data and diagnostics are never reply text.
func (p *cliParser) agyLine(line []byte) error {
	var event struct {
		Event string `json:"event"`
		Step  struct {
			Type string `json:"step_type"`
			Text string `json:"text_delta"`
		} `json:"step_update"`
		Result struct {
			Status   string  `json:"status"`
			Response *string `json:"response"`
			Usage    struct {
				Input  int `json:"input_tokens"`
				Output int `json:"output_tokens"`
			} `json:"usage"`
		} `json:"result"`
	}
	if p.done || json.Unmarshal(line, &event) != nil || event.Event == "" {
		return upstreamError("Antigravity CLI returned invalid stream output")
	}
	switch event.Event {
	case "error":
		return upstreamError("Antigravity CLI could not complete the request")
	case "step_update":
		if event.Step.Type == "agent_response" {
			return p.add(event.Step.Text)
		}
	case "result":
		r := event.Result
		if r.Status != "SUCCESS" || r.Response == nil || r.Usage.Input < 0 || r.Usage.Output < 0 {
			return upstreamError("Antigravity CLI could not complete the request")
		}
		// Some turns emit only a result. Send any missing suffix exactly once.
		suffix, ok := strings.CutPrefix(*r.Response, p.result.Text)
		if !ok {
			return upstreamError("Antigravity CLI final output did not match the streamed response")
		}
		if err := p.add(suffix); err != nil {
			return err
		}
		p.result.Usage = engine.Usage{InputTokens: r.Usage.Input, OutputTokens: r.Usage.Output}
		p.result.FinishReason = "stop"
		p.done = true
	}
	return nil
}
