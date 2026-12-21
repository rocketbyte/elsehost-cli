// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package configure

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
)

// EventVersion is the version of the event format.
const EventVersion = 1

// Event kinds.
const (
	KindStarted  = "started"
	KindContext  = "context"
	KindRead     = "read"
	KindSearch   = "search"
	KindValidate = "validate"
	KindNote     = "note"
	KindProposal = "proposal"
	KindFinished = "finished"
	KindError    = "error"
)

// Event is one step of a run, for people to follow. The format is stable:
// fields are only added.
type Event struct {
	V     int    `json:"v"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	// Detail adds what's useful to know, such as a validation's problems.
	Detail string `json:"detail,omitempty"`
	// Failed marks a step that didn't succeed (such as a denied read or a
	// validation with problems).
	Failed bool `json:"failed,omitempty"`
}

// maxNote is the longest note shown, in characters.
const maxNote = 600

// translator turns Claude Code's stream-json output into events. It ignores
// what it doesn't recognize, so that new Claude Code versions don't break
// the view.
type translator struct {
	directory string
	// pending are tool calls waiting for their results, by ID.
	pending map[string]toolCall
	result  Result
	// failure is set when Claude Code reports that the run failed.
	failure string
}

type toolCall struct {
	name  string
	input map[string]any
}

func newTranslator(directory string) *translator {
	return &translator{directory: directory, pending: map[string]toolCall{}}
}

// streamMessage is a line of Claude Code's stream-json output.
type streamMessage struct {
	Type       string  `json:"type"`
	Subtype    string  `json:"subtype"`
	IsError    bool    `json:"is_error"`
	Result     string  `json:"result"`
	CostUSD    float64 `json:"total_cost_usd"`
	Turns      int     `json:"num_turns"`
	MCPServers []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	} `json:"mcp_servers"`
	Message struct {
		Content []contentBlock `json:"content"`
	} `json:"message"`
}

type contentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     map[string]any  `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	Content   json.RawMessage `json:"content"`
}

// translate returns the events for one line of output.
func (t *translator) translate(line []byte) []Event {
	var message streamMessage
	if json.Unmarshal(line, &message) != nil {
		return nil
	}
	var events []Event
	switch message.Type {
	case "system":
		if message.Subtype == "init" {
			for _, server := range message.MCPServers {
				if server.Name == ServerName && server.Status != "connected" {
					t.failure = "Elsehost's tools didn't start in Claude Code (" + server.Status + ")"
					events = append(events, Event{Kind: KindError, Title: t.failure, Failed: true})
				}
			}
		}
	case "assistant":
		for _, block := range message.Message.Content {
			switch block.Type {
			case "text":
				if text := strings.TrimSpace(block.Text); text != "" {
					events = append(events, Event{Kind: KindNote, Title: truncate(text, maxNote)})
				}
			case "tool_use":
				t.pending[block.ID] = toolCall{name: block.Name, input: block.Input}
				if event, ok := t.started(block.Name, block.Input); ok {
					events = append(events, event)
				}
			}
		}
	case "user":
		for _, block := range message.Message.Content {
			if block.Type != "tool_result" {
				continue
			}
			call, ok := t.pending[block.ToolUseID]
			if !ok {
				continue
			}
			delete(t.pending, block.ToolUseID)
			if event, ok := t.finished(call, block); ok {
				events = append(events, event)
			}
		}
	case "result":
		t.result = Result{CostUSD: message.CostUSD, Turns: message.Turns}
		if message.IsError || (message.Subtype != "" && message.Subtype != "success") {
			reason := strings.TrimSpace(message.Result)
			if reason == "" {
				reason = strings.ReplaceAll(strings.TrimPrefix(message.Subtype, "error_"), "_", " ")
			}
			t.failure = "Claude Code stopped: " + truncate(reason, maxNote)
			events = append(events, Event{Kind: KindError, Title: t.failure, Failed: true})
			break
		}
		detail := fmt.Sprintf("%d turns", message.Turns)
		if message.CostUSD > 0 {
			detail += fmt.Sprintf(", about $%.2f of your Claude plan", message.CostUSD)
		}
		events = append(events, Event{Kind: KindFinished, Title: "Claude Code finished", Detail: detail})
	}
	for i := range events {
		events[i].V = EventVersion
	}
	return events
}

// started returns the event for a tool call that starts, if it has one.
// Reads and searches are reported when their results arrive, so that a
// denied read is reported once, as denied.
func (t *translator) started(name string, input map[string]any) (Event, bool) {
	switch name {
	case toolNamePrefix + ToolContext:
		return Event{Kind: KindContext, Title: "Reading Elsehost's guide and what detection found"}, true
	}
	return Event{}, false
}

// finished returns the event for a tool call's result.
func (t *translator) finished(call toolCall, block contentBlock) (Event, bool) {
	text := resultText(block.Content)
	switch call.name {
	case "Read":
		event := Event{Kind: KindRead, Title: "Read " + t.relative(stringInput(call.input, "file_path"))}
		if block.IsError {
			event.Title = "Couldn't read " + t.relative(stringInput(call.input, "file_path"))
			event.Detail, event.Failed = "not allowed, or it doesn't exist", true
		}
		return event, true
	case "Glob", "Grep":
		pattern := stringInput(call.input, "pattern")
		title := "Searched for " + pattern
		if call.name == "Glob" {
			title = "Listed files matching " + pattern
		}
		if folder := stringInput(call.input, "path"); folder != "" {
			title += " in " + t.relative(folder)
		}
		return Event{Kind: KindSearch, Title: title, Failed: block.IsError}, true
	case toolNamePrefix + ToolValidate:
		if block.IsError {
			return Event{Kind: KindValidate, Title: "Validation refused", Detail: truncate(text, maxNote), Failed: true}, true
		}
		var validation Validation
		if json.Unmarshal([]byte(text), &validation) != nil {
			return Event{Kind: KindValidate, Title: "Validated elsehost.yaml"}, true
		}
		if validation.Valid {
			detail := ""
			if len(validation.Warnings) > 0 {
				detail = strings.Join(validation.Warnings, "; ")
			}
			return Event{Kind: KindValidate, Title: "elsehost.yaml is valid", Detail: detail}, true
		}
		problems := make([]string, 0, len(validation.Problems))
		for _, problem := range validation.Problems {
			problems = append(problems, problem.String())
		}
		return Event{
			Kind:   KindValidate,
			Title:  fmt.Sprintf("elsehost.yaml has %d %s", len(problems), plural(len(problems), "problem", "problems")),
			Detail: truncate(strings.Join(problems, "\n"), maxNote*2), Failed: true,
		}, true
	case toolNamePrefix + ToolPropose:
		if block.IsError {
			return Event{Kind: KindProposal, Title: "Proposal refused", Detail: truncate(text, maxNote), Failed: true}, true
		}
		return Event{Kind: KindProposal, Title: "Proposed elsehost.yaml for your review", Detail: stringInput(call.input, "summary")}, true
	}
	return Event{}, false
}

// relative shows a path relative to the project, when it's inside it.
func (t *translator) relative(path string) string {
	if path == "" {
		return "the project"
	}
	if relative, err := filepath.Rel(t.directory, path); err == nil && !strings.HasPrefix(relative, "..") {
		if relative == "." {
			return "the project"
		}
		return filepath.ToSlash(relative)
	}
	return path
}

// resultText returns a tool result's text, which is a string or a list of
// content blocks.
func resultText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	parts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		if block.Type == "text" {
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func stringInput(input map[string]any, key string) string {
	value, _ := input[key].(string)
	return value
}

func truncate(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit-1]) + "…"
}

func plural(count int, one, many string) string {
	if count == 1 {
		return one
	}
	return many
}
