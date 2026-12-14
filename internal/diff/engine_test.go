package diff

import (
	"testing"

	"github.com/letwir/flac_tagger/internal/model"
)

func TestSanitizeProposalBlocksDateDowngrade(t *testing.T) {
	cur := model.TagSet{"DATE": {"1999-10-19"}}
	prop := model.TagSet{"DATE": {"1998"}, "COMPOSER": {"Composer A"}}

	sanitized := SanitizeProposal(cur, prop)
	if got := sanitized.First("DATE"); got != "" {
		t.Fatalf("expected DATE downgrade to be stripped, got %q", got)
	}
	if got := sanitized.First("COMPOSER"); got != "Composer A" {
		t.Fatalf("expected COMPOSER preserved, got %q", got)
	}

	// Upgrading precision YYYY -> YYYY-MM-DD should be allowed
	cur2 := model.TagSet{"DATE": {"1999"}}
	prop2 := model.TagSet{"DATE": {"1999-10-19"}}
	sanitized2 := SanitizeProposal(cur2, prop2)
	if got := sanitized2.First("DATE"); got != "1999-10-19" {
		t.Fatalf("expected DATE upgrade allowed, got %q", got)
	}
}
