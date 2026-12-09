package autotitle

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
)

const (
	MaxTurns          = 3
	MaxScanBytes      = int64(8 * 1024 * 1024)
	MaxUserRunes      = 500
	MaxAssistantRunes = 250

	transcriptHeadLen = 128
)

// Turn holds a cleaned user prompt and optional truncated assistant reply from one conversation turn.
type Turn struct {
	User      string
	Assistant string
}

// ScanState tracks incremental forward scanning progress for a conversation's transcript.jsonl.
type ScanState struct {
	ConvID   string
	Offset   int64
	Head     []byte
	Partial  []byte
	Scanned  int64
	Turns    []Turn
	Complete bool
}

type transcriptEntry struct {
	Source  string `json:"source"`
	Type    string `json:"type"`
	Content string `json:"content"`
}

// UpdateScan incrementally scans transcriptPath from the beginning up to MaxTurns user turns
// (or MaxScanBytes), returning a copy of the collected turns.
func UpdateScan(st *ScanState, convID, transcriptPath string) ([]Turn, error) {
	if st == nil {
		return nil, nil
	}
	if st.ConvID != convID {
		*st = ScanState{ConvID: convID}
	}
	if strings.TrimSpace(convID) == "" || strings.TrimSpace(transcriptPath) == "" {
		return cloneTurns(st.Turns), nil
	}
	if st.Complete {
		return cloneTurns(st.Turns), nil
	}

	f, err := os.Open(transcriptPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cloneTurns(st.Turns), nil
		}
		return cloneTurns(st.Turns), err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return cloneTurns(st.Turns), err
	}
	size := info.Size()

	// Detect truncation or file rewrite via size shrinkage or head fingerprint mismatch.
	if size < st.Offset || (len(st.Head) > 0 && !sameFileHead(f, st.Head)) {
		*st = ScanState{ConvID: convID}
	}
	if size == st.Offset {
		return cloneTurns(st.Turns), nil
	}

	if len(st.Head) < transcriptHeadLen && size > 0 {
		st.Head = readFileHead(f, transcriptHeadLen)
	}

	remaining := MaxScanBytes - st.Scanned
	if remaining <= 0 {
		st.Complete = true
		return cloneTurns(st.Turns), nil
	}

	if _, err := f.Seek(st.Offset, io.SeekStart); err != nil {
		return cloneTurns(st.Turns), err
	}

	rd := bufio.NewReaderSize(io.LimitReader(f, remaining), 64*1024)
	for {
		chunk, readErr := rd.ReadBytes('\n')
		if len(chunk) > 0 {
			st.Offset += int64(len(chunk))
			st.Scanned += int64(len(chunk))
		}
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return cloneTurns(st.Turns), readErr
		}
		if errors.Is(readErr, io.EOF) {
			if len(chunk) > 0 {
				if st.Scanned >= MaxScanBytes {
					st.Partial = nil
					st.Complete = true
				} else {
					st.Partial = append(st.Partial, chunk...)
				}
			} else if st.Scanned >= MaxScanBytes {
				st.Partial = nil
				st.Complete = true
			}
			break
		}

		var line []byte
		if len(st.Partial) > 0 {
			line = append(st.Partial, chunk...)
			st.Partial = nil
		} else {
			line = chunk
		}
		line = bytes.TrimRight(line, "\r\n")
		consumeTranscriptLine(st, line)
		if len(st.Turns) >= MaxTurns {
			st.Complete = true
			break
		}
		if st.Scanned >= MaxScanBytes {
			st.Complete = true
			break
		}
	}

	return cloneTurns(st.Turns), nil
}

func consumeTranscriptLine(st *ScanState, line []byte) {
	hasUser := bytes.Contains(line, []byte(`"USER_INPUT"`))
	hasModel := bytes.Contains(line, []byte(`"PLANNER_RESPONSE"`))
	if !hasUser && !hasModel {
		return
	}
	var entry transcriptEntry
	if err := json.Unmarshal(line, &entry); err != nil {
		return
	}
	switch strings.ToUpper(strings.TrimSpace(entry.Type)) {
	case "USER_INPUT":
		src := strings.ToUpper(strings.TrimSpace(entry.Source))
		if src != "" && src != "USER_EXPLICIT" {
			return
		}
		text := ExtractUserText(entry.Content)
		if text == "" {
			return
		}
		if len(st.Turns) < MaxTurns {
			st.Turns = append(st.Turns, Turn{User: TruncateRunes(text, MaxUserRunes)})
		}
	case "PLANNER_RESPONSE":
		if len(st.Turns) == 0 || st.Turns[len(st.Turns)-1].Assistant != "" {
			return
		}
		src := strings.ToUpper(strings.TrimSpace(entry.Source))
		if src != "" && src != "MODEL" {
			return
		}
		reply := strings.TrimSpace(entry.Content)
		if reply == "" {
			return
		}
		st.Turns[len(st.Turns)-1].Assistant = TruncateRunes(reply, MaxAssistantRunes)
	}
}

// ExtractUserText extracts the actual user message from agy's USER_INPUT content,
// preferring <USER_REQUEST> blocks and stripping trailing metadata tags.
func ExtractUserText(raw string) string {
	const openTag = "<USER_REQUEST>"
	const closeTag = "</USER_REQUEST>"

	if strings.Contains(raw, openTag) {
		var parts []string
		rest := raw
		for {
			start := strings.Index(rest, openTag)
			if start < 0 {
				break
			}
			rest = rest[start+len(openTag):]
			end := strings.Index(rest, closeTag)
			var body string
			if end >= 0 {
				body = rest[:end]
				rest = rest[end+len(closeTag):]
			} else {
				body = rest
				rest = ""
			}
			if cleaned := strings.TrimSpace(body); cleaned != "" {
				parts = append(parts, cleaned)
			}
		}
		return strings.TrimSpace(strings.Join(parts, "\n"))
	}

	cleaned := stripXMLBlock(raw, "ADDITIONAL_METADATA")
	cleaned = stripXMLBlock(cleaned, "USER_SETTINGS_CHANGE")
	return strings.TrimSpace(cleaned)
}

func stripXMLBlock(s, tag string) string {
	openTag := "<" + tag + ">"
	closeTag := "</" + tag + ">"
	for {
		start := strings.Index(s, openTag)
		if start < 0 {
			return s
		}
		after := s[start+len(openTag):]
		end := strings.Index(after, closeTag)
		if end < 0 {
			return s[:start]
		}
		s = s[:start] + after[end+len(closeTag):]
	}
}

// TruncateRunes truncates s to at most max runes, appending "…" when truncated.
func TruncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max == 1 {
		return "…"
	}
	return string(r[:max-1]) + "…"
}

func cloneTurns(in []Turn) []Turn {
	if len(in) == 0 {
		return nil
	}
	out := make([]Turn, len(in))
	copy(out, in)
	return out
}

func readFileHead(f *os.File, n int) []byte {
	buf := make([]byte, n)
	readN, _ := f.ReadAt(buf, 0)
	return buf[:readN]
}

func sameFileHead(f *os.File, want []byte) bool {
	if len(want) == 0 {
		return true
	}
	buf := make([]byte, len(want))
	n, _ := f.ReadAt(buf, 0)
	return n == len(want) && bytes.Equal(buf, want)
}
