package diff

import (
	"slices"
	"strings"

	"github.com/letwir/flac_tagger/internal/model"
)

// CompareTags computes field-by-field diffs for all TargetFields.
func CompareTags(current, proposed model.TagSet) []model.FieldDiff {
	diffs := make([]model.FieldDiff, 0, len(model.TargetFields))
	for _, field := range model.TargetFields {
		cur := current.Get(field)
		prop := proposed.Get(field)
		diffs = append(diffs, model.FieldDiff{
			Field:    field,
			Current:  cur,
			Proposed: prop,
			Changed:  !equalNormalized(cur, prop),
		})
	}
	return diffs
}

// HasAnyDiff returns true if at least one TargetField differs and has a non-empty proposal.
func HasAnyDiff(diffs []model.FieldDiff) bool {
	for _, d := range diffs {
		if d.Changed && len(d.Proposed) > 0 {
			return true
		}
	}
	return false
}

// SanitizeProposal enforces deterministic safety rules in Go (not relying solely on LLM prompts):
// - Never downgrade DATE precision (e.g. YYYY-MM-DD -> YYYY or YYYY-MM).
func SanitizeProposal(current, proposed model.TagSet) model.TagSet {
	out := proposed.Clone()
	curDate := strings.TrimSpace(current.First("DATE"))
	propDate := strings.TrimSpace(out.First("DATE"))
	if curDate != "" && propDate != "" && datePrecision(propDate) < datePrecision(curDate) {
		delete(out, "DATE")
	}
	return out
}

func datePrecision(d string) int {
	d = strings.TrimSpace(d)
	switch {
	case len(d) >= 10 && d[4] == '-' && d[7] == '-':
		return 3 // YYYY-MM-DD
	case len(d) >= 7 && d[4] == '-':
		return 2 // YYYY-MM
	case len(d) >= 4:
		return 1 // YYYY
	default:
		return 0
	}
}

func equalNormalized(a, b []string) bool {
	na := normalizeSlice(a)
	nb := normalizeSlice(b)
	return slices.Equal(na, nb)
}

func normalizeSlice(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.ToLower(strings.TrimSpace(strings.Join(strings.Fields(s), " ")))
		if s != "" {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out
}
