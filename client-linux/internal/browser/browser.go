// Package browser drives the machine's REAL browser through the local browse
// relay (the Chrome extension the user already has). The relay listens on
// 127.0.0.1 only and needs its local token, so nothing is exposed to the
// network: this works only because the agent runs as the same user.
package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Jeisson005/omni-remote-control/client-linux/internal/executor"
)

const defaultPort = 19988

func home() string {
	h, _ := os.UserHomeDir()
	return h
}

func tokenPath() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "browse", "relay-token")
	}
	return filepath.Join(home(), ".local", "share", "browse", "relay-token")
}

// relayPort finds the relay's port: env, else the most recent relay state
// (~/.local/state/browse/relays/<port>/relay.json), else the default.
func relayPort() int {
	if v := os.Getenv("OPENCODE_BROWSER_PORT"); v != "" {
		if p, err := strconv.Atoi(v); err == nil && p > 0 {
			return p
		}
	}
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		base = filepath.Join(home(), ".local", "state")
	}
	files, _ := filepath.Glob(filepath.Join(base, "browse", "relays", "*", "relay.json"))
	sort.Sort(sort.Reverse(sort.StringSlice(files)))
	for _, f := range files {
		var st struct {
			Port int `json:"port"`
		}
		if data, err := os.ReadFile(f); err == nil && json.Unmarshal(data, &st) == nil && st.Port > 0 {
			return st.Port
		}
	}
	return defaultPort
}

func token() (string, error) {
	data, err := os.ReadFile(tokenPath())
	if err != nil {
		return "", fmt.Errorf("browse relay token not found (%s): is browse installed?", tokenPath())
	}
	return strings.TrimSpace(string(data)), nil
}

type relayReply struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	Structured json.RawMessage `json:"structuredContent"`
	IsError    bool            `json:"isError"`
}

// Call runs one relay tool ("status", "tabs", "execute") with its arguments.
func Call(ctx context.Context, tool string, args map[string]any) (json.RawMessage, error) {
	tok, err := token()
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(map[string]any{"name": tool, "arguments": args})
	url := fmt.Sprintf("http://127.0.0.1:%d/tools/call", relayPort())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 90 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("browse relay: %w (is the relay running and the extension connected?)", err)
	}
	defer res.Body.Close()
	var reply relayReply
	if err := json.NewDecoder(res.Body).Decode(&reply); err != nil {
		return nil, fmt.Errorf("browse relay replied HTTP %d", res.StatusCode)
	}
	text := ""
	for _, c := range reply.Content {
		if c.Type == "text" {
			text += c.Text
		}
	}
	if reply.IsError {
		if text == "" {
			text = "browse relay returned an error"
		}
		return nil, errors.New(text)
	}
	if len(reply.Structured) > 0 && string(reply.Structured) != "null" {
		return reply.Structured, nil
	}
	if text != "" {
		return json.RawMessage(text), nil
	}
	return nil, errors.New("empty reply from the browse relay")
}

// Status mirrors the relay's status tool: the browser's state is nested under
// "extension".
type Status struct {
	Connected bool `json:"connected"`
	Extension struct {
		Connected        bool `json:"connected"`
		BrowserConnected bool `json:"browserConnected"`
	} `json:"extension"`
}

// Available reports whether the relay answers and the browser is connected
// (used for the panel's capability icon).
func Available() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	raw, err := Call(ctx, "status", map[string]any{})
	if err != nil {
		return false
	}
	var st Status
	if json.Unmarshal(raw, &st) != nil {
		return false
	}
	return st.Connected && st.Extension.Connected && st.Extension.BrowserConnected
}

// Execute runs a "browser" command from the server:
//
//	action=status                     -> relay status
//	action=tabs {arguments:{...}}     -> list/open/close tabs (browse's tabs args)
//	action=execute {code} [arguments] -> run JavaScript with `page` (Playwright-style)
//	action=call {tool, arguments}     -> any relay tool
func Execute(payload map[string]any) *executor.ExecutionResult {
	action, _ := payload["action"].(string)
	args := map[string]any{}
	if a, ok := payload["arguments"].(map[string]any); ok {
		args = a
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var tool string
	switch action {
	case "", "status":
		tool = "status"
	case "tabs":
		tool = "tabs"
	case "execute":
		tool = "execute"
		code, _ := payload["code"].(string)
		if code == "" {
			return &executor.ExecutionResult{ExitCode: 1, Error: "execute needs code"}
		}
		args["code"] = code
	case "call":
		tool, _ = payload["tool"].(string)
		if tool == "" {
			return &executor.ExecutionResult{ExitCode: 1, Error: "call needs tool"}
		}
	default:
		return &executor.ExecutionResult{ExitCode: 1, Error: "unknown browser action: " + action}
	}
	raw, err := Call(ctx, tool, args)
	if err != nil {
		return &executor.ExecutionResult{ExitCode: 1, Error: err.Error()}
	}
	return &executor.ExecutionResult{ExitCode: 0, Output: string(raw)}
}
