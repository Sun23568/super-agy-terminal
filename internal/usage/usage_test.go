package usage

import (
	"testing"
	"time"
)

func TestParseOutputJSON(t *testing.T) {
	raw := []byte("\r⠋ Fetching usage...\n" + `{"conversation_id":"","status":"SUCCESS","response":"Gemini Models\tWeekly Limit Remaining\t85%\t2026-12-13T04:18:42Z\n","command":{"name":"usage","data":{"description":"Shared quota info.","groups":[{"name":"Gemini Models","description":"Models within this group: Gemini 4 Neon","buckets":[{"id":"gemini-weekly","name":"Weekly Limit Remaining","description":"Refreshes in 4 days.","window":"weekly","remaining_fraction":0.852,"reset_time":"2026-12-13T04:18:42Z"},{"id":"gemini-5h","name":"Five Hour Limit Remaining","description":"Refreshes in 3 hours.","window":"5h","remaining_fraction":0.813,"reset_time":"2026-12-08T12:03:50Z"}]},{"name":"Claude and GPT models","description":"Models within this group: Claude Opus 5.5","buckets":[{"id":"3p-weekly","name":"Weekly Limit Remaining","description":"Refreshes soon.","window":"weekly","remaining_fraction":0.071,"reset_time":"2026-12-08T13:20:17Z"},{"id":"3p-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":1,"reset_time":"1970-01-01T00:00:00Z"}]}]}}}` + "\n")
	now := time.Date(2026, 12, 8, 8, 30, 0, 0, time.UTC)

	rep, err := ParseOutput(raw, now)
	if err != nil {
		t.Fatalf("ParseOutput error: %v", err)
	}
	if rep.Description != "Shared quota info." {
		t.Fatalf("Description = %q", rep.Description)
	}
	if rep.FetchedAt != "2026-12-08T08:30:00Z" {
		t.Fatalf("FetchedAt = %q", rep.FetchedAt)
	}
	if len(rep.Groups) != 2 {
		t.Fatalf("len(Groups) = %d, want 2", len(rep.Groups))
	}
	if rep.Groups[0].Name != "Gemini Models" || len(rep.Groups[0].Buckets) != 2 {
		t.Fatalf("group[0] = %+v", rep.Groups[0])
	}
	b0 := rep.Groups[0].Buckets[0]
	if b0.ID != "gemini-weekly" || b0.Window != "weekly" || b0.RemainingFraction != 0.852 || b0.ResetTime != "2026-12-13T04:18:42Z" {
		t.Fatalf("bucket[0] = %+v", b0)
	}
	b3 := rep.Groups[1].Buckets[1]
	if b3.RemainingFraction != 1 || b3.ResetTime != "1970-01-01T00:00:00Z" {
		t.Fatalf("bucket[3] = %+v", b3)
	}
}

func TestParseOutputErrorStatusAndFallback(t *testing.T) {
	now := time.Date(2026, 12, 8, 8, 30, 0, 0, time.UTC)

	if _, err := ParseOutput([]byte(`{"status":"ERROR","response":"not logged in"}`), now); err == nil {
		t.Fatal("expected error for non-SUCCESS status")
	}

	if _, err := ParseOutput([]byte("   \r\n  "), now); err == nil {
		t.Fatal("expected error for empty output")
	}

	// Plain-text fallback when JSON is absent but readable quota lines exist.
	rep, err := ParseOutput([]byte("Quota:\nGemini Models  Weekly Limit Remaining  85%  2026-12-13 12:18 CST\n"), now)
	if err != nil {
		t.Fatalf("fallback ParseOutput error: %v", err)
	}
	if len(rep.Groups) != 0 || rep.RawText == "" {
		t.Fatalf("expected RawText fallback, got %+v", rep)
	}
}
