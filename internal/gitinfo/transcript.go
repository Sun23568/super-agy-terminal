package gitinfo

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
)

// MaxInitialTranscriptScan caps how much of an existing transcript.jsonl is scanned on first attach.
const MaxInitialTranscriptScan int64 = 2 * 1024 * 1024

const transcriptHeadLen = 128

// TranscriptState tracks incremental scanning progress for a pane's agy transcript.jsonl.
type TranscriptState struct {
	ConvID         string
	Offset         int64
	Head           []byte
	Partial        []byte
	DetectedGitDir string
}

type transcriptLine struct {
	ToolCalls []transcriptToolCall `json:"tool_calls"`
}

type transcriptToolCall struct {
	Name string            `json:"name"`
	Args map[string]string `json:"args"`
}

// UpdateTranscriptWorktree incrementally reads newly appended lines from transcriptPath
// and updates st.DetectedGitDir with the active linked worktree gitDir (or "" for startup/main).
func UpdateTranscriptWorktree(st *TranscriptState, convID, transcriptPath, mainRoot string, worktrees []Worktree) (string, error) {
	if st == nil {
		return "", nil
	}
	if st.ConvID != convID {
		*st = TranscriptState{ConvID: convID}
	}
	if strings.TrimSpace(convID) == "" || strings.TrimSpace(transcriptPath) == "" {
		return st.DetectedGitDir, nil
	}

	f, err := os.Open(transcriptPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return st.DetectedGitDir, nil
		}
		return st.DetectedGitDir, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return st.DetectedGitDir, err
	}
	size := info.Size()

	// Detect truncation or file rewrite via size shrinkage or head fingerprint mismatch.
	if size < st.Offset || (len(st.Head) > 0 && !sameFileHead(f, st.Head)) {
		st.Offset = 0
		st.Head = nil
		st.Partial = nil
		st.DetectedGitDir = ""
	}

	if size == st.Offset {
		return st.DetectedGitDir, nil
	}

	skipPartialFirst := false
	if st.Offset == 0 && len(st.Head) == 0 && size > MaxInitialTranscriptScan {
		st.Offset = size - MaxInitialTranscriptScan
		skipPartialFirst = true
	}

	if _, err := f.Seek(st.Offset, io.SeekStart); err != nil {
		return st.DetectedGitDir, err
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return st.DetectedGitDir, err
	}
	if len(data) == 0 {
		return st.DetectedGitDir, nil
	}

	st.Offset += int64(len(data))
	if len(st.Head) < transcriptHeadLen {
		st.Head = readFileHead(f, transcriptHeadLen)
	}

	if skipPartialFirst {
		if nl := bytes.IndexByte(data, '\n'); nl >= 0 {
			data = data[nl+1:]
		} else {
			// Entire tail had no newline; keep as partial without parsing mid-line garbage.
			st.Partial = nil
			return st.DetectedGitDir, nil
		}
	}

	buf := append(st.Partial, data...)
	for {
		nl := bytes.IndexByte(buf, '\n')
		if nl < 0 {
			break
		}
		line := buf[:nl]
		if next, changed := AnalyzeTranscriptLine(line, mainRoot, worktrees, st.DetectedGitDir); changed {
			st.DetectedGitDir = next
		}
		buf = buf[nl+1:]
	}
	st.Partial = append([]byte(nil), buf...)
	return st.DetectedGitDir, nil
}

// AnalyzeTranscriptLine inspects tool_calls in one JSONL transcript line and returns
// the next detected linked worktree gitDir ("" for startup/main) and whether it changed.
func AnalyzeTranscriptLine(line []byte, mainRoot string, worktrees []Worktree, currentGitDir string) (string, bool) {
	if !bytes.Contains(line, []byte(`"tool_calls"`)) {
		return currentGitDir, false
	}
	var rec transcriptLine
	if err := json.Unmarshal(line, &rec); err != nil || len(rec.ToolCalls) == 0 {
		return currentGitDir, false
	}

	cur := currentGitDir
	for _, tc := range rec.ToolCalls {
		switch tc.Name {
		case "write_file", "edit_file":
			rawPath := decodeArg(tc.Args["Path"])
			if gd, isMain, ok := MatchWorktreePath(rawPath, mainRoot, worktrees); ok {
				if isMain {
					cur = ""
				} else {
					cur = gd
				}
			}
		case "run_command":
			cmd := decodeArg(tc.Args["CommandLine"])
			cur = analyzeRunCommand(cmd, mainRoot, worktrees, cur)
		}
	}
	return cur, cur != currentGitDir
}

func analyzeRunCommand(cmd, mainRoot string, worktrees []Worktree, currentGitDir string) string {
	tokens := shellTokens(cmd)
	if len(tokens) == 0 {
		return currentGitDir
	}

	// 1. Worktree removal/cleanup commands clear active worktree rather than entering it.
	if removedGD, isPrune, isRemove := detectWorktreeRemoval(tokens, mainRoot, worktrees); isRemove {
		if isPrune {
			return ""
		}
		if currentGitDir != "" && (removedGD == "" || SameGitDir(removedGD, currentGitDir)) {
			return ""
		}
		return currentGitDir
	}

	// 2. Explicit target directives: git worktree add <path>, cd <path>, git -C <path>.
	if gd, ok := detectDirectedWorktree(tokens, mainRoot, worktrees); ok {
		return gd
	}

	// 3. Fallback: scan all command tokens for linked worktrees; switch only if unambiguous.
	var matchedGD string
	ambiguous := false
	for _, tok := range tokens {
		if isShellOp(tok) || strings.HasPrefix(tok, "-") {
			continue
		}
		gd, isMain, ok := MatchWorktreePath(tok, mainRoot, worktrees)
		if !ok || isMain {
			continue
		}
		if matchedGD == "" {
			matchedGD = gd
		} else if !SameGitDir(matchedGD, gd) {
			ambiguous = true
			break
		}
	}
	if ambiguous {
		return currentGitDir
	}
	if matchedGD != "" {
		return matchedGD
	}

	// 4. No linked worktree referenced: check for main-repo git branch/commit mutations.
	if currentGitDir != "" && hasMainGitMutation(tokens) {
		return ""
	}
	return currentGitDir
}

func detectWorktreeRemoval(tokens []string, mainRoot string, worktrees []Worktree) (removedGD string, isPrune bool, isRemove bool) {
	for _, sub := range splitSubcommands(tokens) {
		if len(sub) == 0 {
			continue
		}
		head := strings.ToLower(sub[0])
		if head == "git" {
			subCmd, rest := gitSubcommand(sub[1:])
			if subCmd == "worktree" && len(rest) > 0 {
				action := strings.ToLower(rest[0])
				if action == "prune" {
					return "", true, true
				}
				if action == "remove" {
					for _, arg := range rest[1:] {
						if strings.HasPrefix(arg, "-") {
							continue
						}
						if gd, isMain, ok := MatchWorktreePath(arg, mainRoot, worktrees); ok && !isMain {
							return gd, false, true
						}
					}
					return "", false, true
				}
			}
		}
		if head == "rm" || head == "rmdir" {
			hasRecursive := head == "rmdir"
			for _, arg := range sub[1:] {
				if strings.HasPrefix(arg, "-") {
					if strings.ContainsAny(arg[1:], "rR") {
						hasRecursive = true
					}
					continue
				}
				if hasRecursive {
					if gd, isMain, ok := MatchWorktreePath(arg, mainRoot, worktrees); ok && !isMain {
						return gd, false, true
					}
				}
			}
		}
	}
	return "", false, false
}

func detectDirectedWorktree(tokens []string, mainRoot string, worktrees []Worktree) (string, bool) {
	var found string
	for _, sub := range splitSubcommands(tokens) {
		if len(sub) == 0 {
			continue
		}
		head := strings.ToLower(sub[0])
		switch head {
		case "cd":
			for _, arg := range sub[1:] {
				if strings.HasPrefix(arg, "-") {
					continue
				}
				if gd, isMain, ok := MatchWorktreePath(arg, mainRoot, worktrees); ok && !isMain {
					found = gd
				}
				break
			}
		case "git":
			// Check git -C <path>
			for i := 1; i < len(sub); i++ {
				if sub[i] == "-C" && i+1 < len(sub) {
					if gd, isMain, ok := MatchWorktreePath(sub[i+1], mainRoot, worktrees); ok && !isMain {
						found = gd
					}
					i++
					continue
				}
				if !strings.HasPrefix(sub[i], "-") {
					break
				}
				if gitFlagTakesArg(sub[i]) {
					i++
				}
			}
			// Check git worktree add [flags...] <path>
			subCmd, rest := gitSubcommand(sub[1:])
			if subCmd == "worktree" && len(rest) > 1 && strings.EqualFold(rest[0], "add") {
				for i := 1; i < len(rest); i++ {
					arg := rest[i]
					if arg == "-b" || arg == "-B" || arg == "--reason" || arg == "--orphan" {
						i++
						continue
					}
					if strings.HasPrefix(arg, "-") {
						continue
					}
					if gd, isMain, ok := MatchWorktreePath(arg, mainRoot, worktrees); ok && !isMain {
						found = gd
					}
					break
				}
			}
		}
	}
	return found, found != ""
}

func hasMainGitMutation(tokens []string) bool {
	for _, sub := range splitSubcommands(tokens) {
		if len(sub) < 2 || !strings.EqualFold(sub[0], "git") {
			continue
		}
		subCmd, _ := gitSubcommand(sub[1:])
		switch strings.ToLower(subCmd) {
		case "checkout", "switch", "merge", "rebase", "commit", "reset":
			return true
		}
	}
	return false
}

func gitSubcommand(args []string) (string, []string) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") {
			return arg, args[i+1:]
		}
		if gitFlagTakesArg(arg) {
			i++
		}
	}
	return "", nil
}

func gitFlagTakesArg(flag string) bool {
	switch flag {
	case "-C", "-c", "--git-dir", "--work-tree", "--namespace", "--config-env":
		return true
	}
	return false
}

func splitSubcommands(tokens []string) [][]string {
	var subs [][]string
	var cur []string
	for _, tok := range tokens {
		if isShellOp(tok) {
			if len(cur) > 0 {
				subs = append(subs, cur)
				cur = nil
			}
			continue
		}
		cur = append(cur, tok)
	}
	if len(cur) > 0 {
		subs = append(subs, cur)
	}
	return subs
}

func isShellOp(tok string) bool {
	return tok == "&&" || tok == "||" || tok == ";" || tok == "|" || tok == "\n"
}

func shellTokens(cmd string) []string {
	var out []string
	var cur strings.Builder
	var quote byte
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}

	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		if quote != 0 {
			if c == quote {
				quote = 0
				continue
			}
			if quote == '"' && c == '\\' && i+1 < len(cmd) && (cmd[i+1] == '"' || cmd[i+1] == '\\') {
				i++
				cur.WriteByte(cmd[i])
				continue
			}
			cur.WriteByte(c)
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == ' ' || c == '\t' || c == '\r' {
			flush()
			continue
		}
		if c == '\n' || c == ';' {
			flush()
			out = append(out, string(c))
			continue
		}
		if (c == '&' || c == '|') && i+1 < len(cmd) && cmd[i+1] == c {
			flush()
			out = append(out, cmd[i:i+2])
			i++
			continue
		}
		if c == '|' {
			flush()
			out = append(out, "|")
			continue
		}
		cur.WriteByte(c)
	}
	flush()
	return out
}

func decodeArg(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	var unquoted string
	if err := json.Unmarshal([]byte(s), &unquoted); err == nil {
		return unquoted
	}
	return s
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
