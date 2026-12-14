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
