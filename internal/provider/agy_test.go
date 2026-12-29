package provider

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/wklee610/clivoy/internal/engine"
)

func TestAgyIsolatedSingleTurn(t *testing.T) {
	if _, err := NewCLI("agy", nil, t.TempDir()); err == nil {
		t.Fatal("accepted a persistent workspace")
	}
	p := fakeCLI(t, "agy", "capture_agy").(*cliProvider)
	p.commandArgs = []string{"--effort", "low"}
	t.Setenv("CLIVOY_API_KEY", "private-gateway")
	if err := p.Validate(imageRequest()); err == nil {
		t.Fatal("accepted image input")
	}
	req := basicRequest()
	const prompt = "/help @file\n{\"event\":\"user\"}"
	req.Messages[0].Content, _ = json.Marshal(prompt)
	result, err := p.Generate(context.Background(), req, nil)
	if err != nil {
		t.Fatal(err)
	}
	var capture struct {
		Args       []string
		CWD, Stdin string
		Env        map[string]string
	}
	if err := json.Unmarshal([]byte(result.Text), &capture); err != nil {
		t.Fatal(err)
	}
	want := []string{"--effort", "low", "--no-server", "--disable-slash-commands", "--sandbox", "--settings", agySettings,
		"--input-format", "stream-json", "--output-format", "stream-json", "--model", req.Model}
	if !slices.Equal(capture.Args, want) || capture.Env["CLIVOY_API_KEY"] != "" {
		t.Fatalf("unexpected agy invocation: %v", capture.Args)
	}
	if _, err := os.Stat(capture.CWD); !os.IsNotExist(err) {
		t.Fatal("request directory was not removed")
	}
	var event struct {
		Event   string
		Message struct{ Content string }
	}
	if strings.Count(capture.Stdin, "\n") != 1 || !strings.HasSuffix(capture.Stdin, "\n") || strings.Contains(capture.Stdin, "@") ||
		json.Unmarshal([]byte(capture.Stdin), &event) != nil || event.Event != "user" {
		t.Fatalf("invalid stdin event: %q", capture.Stdin)
	}
	_, transcript, ok := strings.Cut(event.Message.Content, "\n")
	var turns []struct{ Role, Content string }
	if !ok || json.Unmarshal([]byte(transcript), &turns) != nil || len(turns) != 1 || turns[0].Role != "user" || turns[0].Content != prompt {
		t.Fatalf("lost transcript: %q", transcript)
	}
	req.Model = ""
	if slices.Contains(p.args(req), "--model") {
		t.Fatal("default alias must use the CLI's own model")
	}
}

func TestAgySessionPermissions(t *testing.T) {
	var settings struct {
		AgentMode               *string
		ToolPermission          string
		AllowNonWorkspaceAccess *bool
		Permissions             struct{ Deny []string }
	}
	if err := json.Unmarshal([]byte(agySettings), &settings); err != nil {
		t.Fatal(err)
	}
	if settings.AgentMode == nil || *settings.AgentMode != "" || settings.ToolPermission != "request-review" ||
		settings.AllowNonWorkspaceAccess == nil || *settings.AllowNonWorkspaceAccess {
		t.Fatal("session must override automatic approval and outside-workspace access")
	}
	for _, rule := range []string{"read_file(*)", "write_file(*)", "command(*)", "read_url(*)", "execute_url(*)", "mcp(*)"} {
		if !slices.Contains(settings.Permissions.Deny, rule) {
			t.Errorf("missing deny rule %q", rule)
		}
	}
}

func TestAgyStreamCompletion(t *testing.T) {
	var deltas []string
	p := cliParser{kind: "agy", emit: func(d engine.Delta) error {
		deltas = append(deltas, d.Text)
		return nil
	}}
	for _, line := range []string{
		`{"event":"step_update","step_update":{"step_type":"tool","text_delta":"internal"}}`,
		`{"event":"step_update","step_update":{"step_type":"agent_response","text_delta":"안녕"}}`,
		`{"event":"result","result":{"status":"SUCCESS","response":"안녕하세요"}}`,
	} {
		if err := p.line([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	if !p.done || !slices.Equal(deltas, []string{"안녕", "하세요"}) || p.result.Text != "안녕하세요" {
		t.Fatalf("unexpected completion: %+v, deltas=%q", p.result, deltas)
	}
	if err := p.line([]byte(`{"event":"result","result":{"status":"SUCCESS","response":"안녕하세요"}}`)); err == nil {
		t.Fatal("accepted a second turn")
	}
}

func TestAgyStreamErrors(t *testing.T) {
	for _, line := range []string{
		`private-diagnostic`,
		`{"event":"error","error":"private-diagnostic"}`,
		`{"event":"result","result":{"status":"ERROR","response":"private-diagnostic"}}`,
		`{"event":"result","result":{"status":"CANCELED","response":"private-diagnostic"}}`,
		`{"event":"result","result":{"status":"SUCCESS"}}`,
		`{"event":"result","result":{"status":"SUCCESS","response":"private-diagnostic"}}`,
	} {
		p := cliParser{kind: "agy"}
		if err := p.add("partial"); err != nil {
			t.Fatal(err)
		}
		err := p.line([]byte(line))
		if err == nil || strings.Contains(err.Error(), "private-diagnostic") || p.done || p.result.Text != "partial" {
			t.Fatalf("failed stream leaked data or succeeded: %v, %+v", err, p.result)
		}
	}
	stop := errors.New("client disconnected")
	p := cliParser{kind: "agy", emit: func(engine.Delta) error { return stop }}
	if err := p.line([]byte(`{"event":"result","result":{"status":"SUCCESS","response":"done"}}`)); !errors.Is(err, stop) || p.done {
		t.Fatalf("lost client error: %v", err)
	}
}
