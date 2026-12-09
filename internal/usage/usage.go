package usage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Bucket represents one quota window (e.g. weekly or 5h) inside a model group.
type Bucket struct {
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	Description       string  `json:"description"`
	Window            string  `json:"window"`
	RemainingFraction float64 `json:"remainingFraction"`
	ResetTime         string  `json:"resetTime"`
}

// Group represents a model quota group returned by `agy usage --json`.
type Group struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Buckets     []Bucket `json:"buckets"`
}

// Report is the parsed account quota usage returned to the frontend.
type Report struct {
	Description string  `json:"description"`
	Groups      []Group `json:"groups"`
	RawText     string  `json:"rawText"`
	FetchedAt   string  `json:"fetchedAt"`
}

type cliPayload struct {
	Status   string `json:"status"`
	Response string `json:"response"`
	Error    string `json:"error"`
	Command  struct {
		Name string `json:"name"`
		Data struct {
			Description string `json:"description"`
			Groups      []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Buckets     []struct {
					ID                string  `json:"id"`
					Name              string  `json:"name"`
					Description       string  `json:"description"`
					Window            string  `json:"window"`
					RemainingFraction float64 `json:"remaining_fraction"`
					ResetTime         string  `json:"reset_time"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?<>=]*[a-zA-Z]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

// ParseOutput parses `agy usage --json` output (tolerating leading spinner text)
// and falls back to cleaned plain text when non-JSON quota text is returned.
func ParseOutput(raw []byte, fetchedAt time.Time) (Report, error) {
	cleaned := strings.TrimSpace(ansiRe.ReplaceAllString(string(raw), ""))
	if cleaned == "" {
		return Report{}, errors.New("未收到用量返回内容")
	}
	ts := fetchedAt.UTC().Format(time.RFC3339)

	if jsonSlice := extractJSONObject(raw); len(jsonSlice) > 0 {
		var p cliPayload
		if err := json.Unmarshal(jsonSlice, &p); err == nil {
			if p.Status != "" && !strings.EqualFold(p.Status, "SUCCESS") {
				detail := strings.TrimSpace(p.Error)
				if detail == "" {
					detail = strings.TrimSpace(p.Response)
				}
				if detail == "" {
					detail = p.Status
				}
				return Report{}, fmt.Errorf("查询用量失败：%s", detail)
			}
			groups := make([]Group, 0, len(p.Command.Data.Groups))
			for _, g := range p.Command.Data.Groups {
				buckets := make([]Bucket, 0, len(g.Buckets))
				for _, b := range g.Buckets {
					buckets = append(buckets, Bucket{
						ID:                b.ID,
						Name:              b.Name,
						Description:       b.Description,
						Window:            b.Window,
						RemainingFraction: b.RemainingFraction,
						ResetTime:         b.ResetTime,
					})
				}
				groups = append(groups, Group{
					Name:        g.Name,
					Description: g.Description,
					Buckets:     buckets,
				})
			}
			return Report{
				Description: strings.TrimSpace(p.Command.Data.Description),
				Groups:      groups,
				RawText:     strings.TrimSpace(p.Response),
				FetchedAt:   ts,
			}, nil
		}
	}

	// Plain-text fallback: drop carriage-return spinner frames, keep final lines.
	lines := strings.Split(cleaned, "\n")
	outLines := make([]string, 0, len(lines))
	for _, line := range lines {
		if idx := strings.LastIndexByte(line, '\r'); idx >= 0 {
			line = line[idx+1:]
		}
		line = strings.TrimSpace(line)
		if line != "" {
			outLines = append(outLines, line)
		}
	}
	rawText := strings.Join(outLines, "\n")
	if rawText == "" {
		return Report{}, errors.New("未能解析用量输出")
	}
	return Report{
		Groups:    []Group{},
		RawText:   rawText,
		FetchedAt: ts,
	}, nil
}

func extractJSONObject(raw []byte) []byte {
	start := bytes.IndexByte(raw, '{')
	end := bytes.LastIndexByte(raw, '}')
	if start < 0 || end <= start {
		return nil
	}
	return raw[start : end+1]
}
