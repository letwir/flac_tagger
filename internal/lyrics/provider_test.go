package lyrics

import "testing"

func TestCandidateBestText(t *testing.T) {
	c1 := Candidate{SyncedLRC: "[00:01.00] Hello", PlainText: "Hello"}
	if got := c1.BestText(); got != "[00:01.00] Hello" {
		t.Errorf("expected synced LRC first, got %q", got)
	}
	c2 := Candidate{PlainText: "Plain only"}
	if got := c2.BestText(); got != "Plain only" {
		t.Errorf("expected plain text fallback, got %q", got)
	}
}
