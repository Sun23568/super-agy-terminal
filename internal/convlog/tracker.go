package convlog

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var convRe = regexp.MustCompile(`(?:Created|Streaming|Resuming) conversation ([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})`)

// Tracker extracts the latest conversation ID from agy log output fed in arbitrary chunks.
type Tracker struct {
	partial []byte
	current string
}

func (t *Tracker) Feed(chunk []byte) (string, bool) {
	buf := append(t.partial, chunk...)
	changed := false
	for {
		i := indexNL(buf)
		if i < 0 {
			break
		}
		if m := convRe.FindSubmatch(buf[:i]); m != nil {
			if id := string(m[1]); id != t.current {
				t.current = id
				changed = true
			}
		}
		buf = buf[i+1:]
	}
	t.partial = append([]byte(nil), buf...)
	return t.current, changed
}

func (t *Tracker) Current() string { return t.current }

func indexNL(b []byte) int {
	for i, c := range b {
		if c == '\n' {
			return i
		}
	}
	return -1
}

// Follow polls path every 500ms and calls onChange when the conversation ID changes.
// A truncated or rewritten file (agy restarted with the same --log-file) is re-read from the start.
func Follow(ctx context.Context, path string, onChange func(id string)) {
	f := &follower{path: path, onChange: onChange}
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		f.poll()
		select {
		case <-ctx.Done():
			f.poll()
			return
		case <-tick.C:
		}
	}
}

const headLen = 128

type follower struct {
	path     string
	onChange func(string)
	tr       Tracker
	off      int64
	head     []byte // first bytes seen at offset 0, used to detect rewrites
}

func (f *follower) poll() {
	file, err := os.Open(f.path)
	if err != nil {
		return
	}
	defer file.Close()
	st, err := file.Stat()
	if err != nil {
		return
	}
	if st.Size() < f.off || !f.sameHead(file) {
		f.off, f.head, f.tr.partial = 0, nil, nil
	}
	if _, err := file.Seek(f.off, io.SeekStart); err != nil {
		return
	}
	data, _ := io.ReadAll(file)
	if len(data) == 0 {
		return
	}
	if len(f.head) < headLen {
		// extend the fingerprint with bytes that fall inside the first headLen
		if f.off < headLen {
			n := int(min(int64(len(data)), headLen-f.off))
			f.head = append(f.head, data[:n]...)
		}
	}
	f.off += int64(len(data))
	if id, ch := f.tr.Feed(data); ch {
		f.onChange(id)
	}
}

func (f *follower) sameHead(file *os.File) bool {
	if len(f.head) == 0 {
		return true
	}
	buf := make([]byte, len(f.head))
	n, _ := file.ReadAt(buf, 0)
	return n == len(buf) && string(buf) == string(f.head)
}

// FromHistoryJSONL finds the last conversationId for wslDir with a timestamp in [from, to].
func FromHistoryJSONL(path, wslDir string, from, to time.Time) (string, bool) {
	return FromHistoryJSONLMatch(path, wslDir, false, from, to)
}

// FromHistoryJSONLMatch finds the last conversationId for workspace with a timestamp in [from, to].
// When caseInsensitive is true, Windows directory keys are normalized (case-insensitive, slashes unified).
func FromHistoryJSONLMatch(path, workspace string, caseInsensitive bool, from, to time.Time) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	wantKey := workspace
	if caseInsensitive {
		wantKey = normalizeWinWorkspace(workspace)
	}
	var best string
	var bestTs int64
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var e struct {
			Timestamp      int64  `json:"timestamp"`
			Workspace      string `json:"workspace"`
			ConversationID string `json:"conversationId"`
		}
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.ConversationID == "" {
			continue
		}
		if caseInsensitive {
			if normalizeWinWorkspace(e.Workspace) != wantKey {
				continue
			}
		} else if e.Workspace != wantKey {
			continue
		}
		ts := time.UnixMilli(e.Timestamp)
		if ts.Before(from) || ts.After(to) {
			continue
		}
		if e.Timestamp >= bestTs {
			best, bestTs = e.ConversationID, e.Timestamp
		}
	}
	return best, best != ""
}

func normalizeWinWorkspace(dir string) string {
	d := strings.TrimSpace(dir)
	if d == "" {
		return ""
	}
	d = strings.ReplaceAll(d, "/", `\`)
	if len(d) >= 2 && d[1] == ':' && strings.TrimRight(d[2:], `\`) == "" {
		return strings.ToLower(d[:2]) + `\`
	}
	return strings.ToLower(strings.TrimRight(d, `\`))
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
