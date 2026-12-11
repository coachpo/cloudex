package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os/exec"
	"testing"

	"github.com/coachpo/cloudex/apps/api/internal/store"
)

func runAcceptanceStartupSnapshots(t *testing.T, commands acceptanceCommands, model string, save func(store.CodexSettings)) {
	t.Helper()
	first := startAcceptanceAppServer(t, commands)
	first.checkContextWindow(65536)
	save(store.CodexSettings{
		ConfigTOML: "model_context_window = 32768\ncheck_for_update_on_startup = false\nweb_search = \"disabled\"\n[analytics]\nenabled = false\n",
		AgentsMD:   "# Fixture instructions\n\nAlways report CLOUDEX_NEW_AGENTS.\n",
	})
	second := startAcceptanceAppServer(t, commands)
	second.checkContextWindow(32768)
	first.checkContextWindow(65536)
	checkAcceptancePrompt(t, commands, "CLOUDEX_NEW_AGENTS")

	// Read global instructions for the first thread after both launches.
	// The gateway fixture checks the actual generation received upstream.
	id := first.startThread(model)
	turnID := first.runTurn(id)
	const name = "Cloudex startup fixture thread"
	first.request("thread/name/set", map[string]string{"threadId": id, "name": name}, nil)
	first.request("config/value/write", map[string]any{
		"keyPath": "model_context_window", "value": 73728, "mergeStrategy": "replace",
	}, nil)
	first.checkContextWindow(73728)
	second.checkContextWindow(32768)
	first.close()

	var resumed struct{ Thread struct{ ID, Name string } }
	second.request("thread/resume", map[string]any{
		"threadId": id, "excludeTurns": true, "approvalPolicy": "never", "sandbox": commands.sandbox,
	}, &resumed)
	if resumed.Thread.ID != id || resumed.Thread.Name != name {
		t.Fatalf("new snapshot did not resume the same named thread: %+v", resumed.Thread)
	}
	var history struct {
		Data []struct {
			ID, Status string
			Items      []struct{ Type, Text string }
		}
	}
	second.request("thread/turns/list", map[string]any{"threadId": id, "itemsView": "full"}, &history)
	found := false
	for _, turn := range history.Data {
		if turn.ID != turnID || turn.Status != "completed" {
			continue
		}
		for _, item := range turn.Items {
			found = found || item.Type == "agentMessage" && item.Text == fixtureSuccess
		}
	}
	if !found {
		t.Fatal("resumed thread did not include the persisted turn result")
	}
	second.close()
	t.Log("second App Server resumed the same named thread and saved turn")

	save(store.CodexSettings{})
	cleared := startAcceptanceAppServer(t, commands)
	cleared.checkContextWindow(0)
	checkAcceptancePrompt(t, commands, "")
	cleared.close()
}

func checkAcceptancePrompt(t *testing.T, commands acceptanceCommands, want string) {
	t.Helper()
	const prompt = "Cloudex instruction probe."
	// The pinned CLI assembles model input with the same global instructions
	// provider as the App Server, without sending a generation request.
	cmd := commands.make("debug", "prompt-input", prompt)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	var items []json.RawMessage
	if err != nil || json.Unmarshal(out, &items) != nil || !bytes.Contains(out, []byte(prompt)) {
		t.Fatalf("Codex did not assemble a prompt: %v\n%s\n%s", err, out, stderr.String())
	}
	for _, marker := range []string{"CLOUDEX_GLOBAL_AGENTS", "CLOUDEX_NEW_AGENTS", "CLOUDEX_LEGACY_AGENTS"} {
		if got := bytes.Contains(out, []byte(marker)); got != (marker == want) {
			t.Errorf("prompt contains %s = %t, want %t", marker, got, marker == want)
		}
	}
}

type acceptanceRPC struct {
	t        *testing.T
	commands acceptanceCommands
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	stdout   io.Reader
	in       *json.Encoder
	out      *bufio.Scanner
	stderr   bytes.Buffer
	sequence int
	waited   bool
}

type acceptanceReply struct {
	ID                    int
	Method                string
	Result, Error, Params json.RawMessage
}

func startAcceptanceAppServer(t *testing.T, commands acceptanceCommands) *acceptanceRPC {
	t.Helper()
	cmd := commands.make("app-server")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	out := bufio.NewScanner(stdout)
	out.Buffer(make([]byte, 65536), 4<<20)
	server := &acceptanceRPC{
		t: t, commands: commands, cmd: cmd, stdin: stdin, stdout: stdout, in: json.NewEncoder(stdin), out: out,
	}
	cmd.Stderr = &server.stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !server.waited {
			_ = stdin.Close()
			_ = cmd.Process.Kill()
			_ = server.wait()
		}
	})
	server.request("initialize", map[string]any{"clientInfo": map[string]string{"name": "cloudex_test", "version": "1.0.0"}}, nil)
	server.send(0, "initialized", nil)
	return server
}

func (s *acceptanceRPC) wait() error {
	err := s.cmd.Wait()
	s.waited = true
	return err
}

func (s *acceptanceRPC) close() {
	s.t.Helper()
	_ = s.stdin.Close()
	_, _ = io.Copy(io.Discard, s.stdout)
	if err := s.wait(); err != nil {
		s.t.Fatalf("app-server shutdown: %v\n%s", err, s.stderr.String())
	}
}

func (s *acceptanceRPC) send(id int, method string, params any) {
	s.t.Helper()
	event := map[string]any{"method": method}
	if id != 0 {
		event["id"] = id
	}
	if params != nil {
		event["params"] = params
	}
	if err := s.in.Encode(event); err != nil {
		s.t.Fatalf("app-server %s: %v", method, err)
	}
}

func (s *acceptanceRPC) next() acceptanceReply {
	s.t.Helper()
	if !s.out.Scan() {
		err := s.wait()
		s.t.Fatalf("app-server stream closed: read=%v process=%v\n%s", s.out.Err(), err, s.stderr.String())
	}
	var e acceptanceReply
	if err := json.Unmarshal(s.out.Bytes(), &e); err != nil {
		s.t.Fatalf("app-server invalid JSON-RPC: %v", err)
	}
	return e
}

func (s *acceptanceRPC) request(method string, params, result any) {
	s.t.Helper()
	s.sequence++
	s.send(s.sequence, method, params)
	for {
		e := s.next()
		if e.ID != s.sequence {
			continue
		}
		if len(e.Error) != 0 {
			s.t.Fatalf("app-server %s: %s", method, e.Error)
		}
		if result != nil {
			if err := json.Unmarshal(e.Result, result); err != nil {
				s.t.Fatalf("app-server %s result: %v", method, err)
			}
		}
		return
	}
}

func (s *acceptanceRPC) checkContextWindow(want int) {
	s.t.Helper()
	var result struct {
		Config struct {
			ContextWindow int `json:"model_context_window"`
		}
	}
	s.request("config/read", map[string]any{"cwd": s.commands.cwd}, &result)
	if result.Config.ContextWindow != want {
		s.t.Errorf("app-server context window = %d, want snapshot value %d", result.Config.ContextWindow, want)
	}
}

func (s *acceptanceRPC) startThread(model string) string {
	s.t.Helper()
	var result struct{ Thread struct{ ID string } }
	s.request("thread/start", map[string]any{
		"model": model, "cwd": s.commands.cwd, "approvalPolicy": "never", "sandbox": s.commands.sandbox,
	}, &result)
	if result.Thread.ID == "" {
		s.t.Fatal("app-server did not provide a thread")
	}
	return result.Thread.ID
}

func (s *acceptanceRPC) runTurn(threadID string) string {
	s.t.Helper()
	s.sequence++
	s.send(s.sequence, "turn/start", map[string]any{
		"threadId": threadID,
		"input":    []map[string]any{{"type": "text", "text": "Call the fixture tools and report their result.", "text_elements": []any{}}},
	})
	message := false
	for {
		e := s.next()
		if e.ID == s.sequence && len(e.Error) != 0 {
			s.t.Fatalf("app-server turn failed to start: %s", e.Error)
		}
		if e.Method == "item/completed" && bytes.Contains(e.Params, []byte(fixtureSuccess)) {
			message = true
		}
		if e.Method == "turn/completed" {
			var done struct{ Turn struct{ ID, Status string } }
			if err := json.Unmarshal(e.Params, &done); err != nil || done.Turn.ID == "" || done.Turn.Status != "completed" || !message {
				s.t.Fatalf("app-server completed without the expected result: %s", e.Params)
			}
			return done.Turn.ID
		}
	}
}
