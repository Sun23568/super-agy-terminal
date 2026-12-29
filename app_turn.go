package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"

	"superter/internal/terminal"
)

// PaneTurnSignal reads only the latest transcript entry. No prompt or reply crosses the bridge.
func (a *App) PaneTurnSignal(id string, startedAt int64) string {
	a.wait()
	p, ok := a.lookupPane(id)
	if !ok || p.ConvID == "" {
		return "unknown"
	}
	return turnSignal(a.transcriptPathFor(terminal.NormalizeKind(p.Terminal), p.ConvID), startedAt)
}

func turnSignal(path string, startedAt int64) string {
	f, err := os.Open(path)
	if err != nil {
		return "unknown"
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || stat.ModTime().UnixMilli() < startedAt || stat.Size() == 0 {
		return "unknown"
	}
	const limit = 64 << 10
	offset := max(0, stat.Size()-limit)
	tail := make([]byte, stat.Size()-offset)
	if _, err := f.ReadAt(tail, offset); err != nil {
		return "unknown"
	}
	tail = bytes.TrimSpace(tail)
	last := bytes.LastIndexByte(tail, '\n')
	if last < 0 && offset > 0 {
		return "unknown"
	}
	var entry struct {
		Type    string            `json:"type"`
		Source  string            `json:"source"`
		Content string            `json:"content"`
		Tools   []json.RawMessage `json:"tool_calls"`
	}
	if json.Unmarshal(tail[last+1:], &entry) != nil {
		return "unknown"
	}
	switch entry.Type {
	case "USER_INPUT":
		return "working"
	case "PLANNER_RESPONSE":
		if len(entry.Tools) != 0 {
			return "working"
		}
		if (entry.Source == "MODEL" || entry.Source == "") && strings.TrimSpace(entry.Content) != "" {
			return "answered"
		}
	}
	return "unknown"
}
