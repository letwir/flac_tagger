package flac

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/letwir/flac_tagger/internal/model"
)

// CueTrack represents a single TRACK block inside an embedded CUESHEET.
type CueTrack struct {
	Number int
	Title  string
	Tags   model.TagSet
}

// CueSheet represents a parsed embedded CUESHEET with lossless line preservation.
type CueSheet struct {
	Raw       string
	AlbumTags model.TagSet
	Tracks    []CueTrack
}

// ParseCueSheet parses an embedded CUESHEET Vorbis Comment string.
func ParseCueSheet(raw string) *CueSheet {
	cs := &CueSheet{
		Raw:       raw,
		AlbumTags: make(model.TagSet),
	}
	lines := splitLines(raw)

	var current *CueTrack
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}

		if strings.HasPrefix(strings.ToUpper(trimmed), "TRACK ") {
			fields := strings.Fields(trimmed)
			if len(fields) >= 2 {
				num, err := strconv.Atoi(fields[1])
				if err == nil {
					if current != nil {
						cs.Tracks = append(cs.Tracks, *current)
					}
					current = &CueTrack{
						Number: num,
						Tags:   make(model.TagSet),
					}
					continue
				}
			}
		}

		key, val, ok := parseCueLine(trimmed)
		if !ok {
			continue
		}

		if current == nil {
			mergeCueTag(cs.AlbumTags, key, val)
		} else {
			if key == "TITLE" {
				current.Title = val
			}
			mergeCueTag(current.Tags, key, val)
		}
	}
	if current != nil {
		cs.Tracks = append(cs.Tracks, *current)
	}

	// Inherit album-level DATE/PERFORMER if missing on track
	for i := range cs.Tracks {
		if len(cs.Tracks[i].Tags.Get("DATE")) == 0 && len(cs.AlbumTags.Get("DATE")) > 0 {
			cs.Tracks[i].Tags.Set("DATE", cs.AlbumTags.Get("DATE"))
		}
		if len(cs.Tracks[i].Tags.Get("PERFORMER")) == 0 && len(cs.AlbumTags.Get("PERFORMER")) > 0 {
			cs.Tracks[i].Tags.Set("PERFORMER", cs.AlbumTags.Get("PERFORMER"))
		}
	}

	return cs
}

// UpdateCueSheet losslessly updates specified tag keys for given 1-based track numbers.
// All FILE, INDEX, FLAGS, ISRC, PREGAP, POSTGAP, and unrelated lines are preserved verbatim.
func UpdateCueSheet(raw string, updates map[int]model.TagSet) string {
	if len(updates) == 0 {
		return raw
	}
	eol := "\n"
	if strings.Contains(raw, "\r\n") {
		eol = "\r\n"
	}
	lines := splitLines(raw)

	var out []string
	var currentTrack int
	var blockLines []string

	flushBlock := func() {
		if currentTrack == 0 {
			out = append(out, blockLines...)
			blockLines = nil
			return
		}
		upd, hasUpd := updates[currentTrack]
		if !hasUpd || len(upd) == 0 {
			out = append(out, blockLines...)
			blockLines = nil
			return
		}
		out = append(out, applyTrackBlockUpdates(blockLines, upd)...)
		blockLines = nil
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToUpper(trimmed), "TRACK ") {
			fields := strings.Fields(trimmed)
			if len(fields) >= 2 {
				if num, err := strconv.Atoi(fields[1]); err == nil {
					flushBlock()
					currentTrack = num
					blockLines = []string{line}
					continue
				}
			}
		}
		blockLines = append(blockLines, line)
	}
	flushBlock()

	return strings.Join(out, eol)
}

func applyTrackBlockUpdates(blockLines []string, upd model.TagSet) []string {
	// Determine indentation used in this TRACK block (default 4 spaces)
	indent := "    "
	for _, l := range blockLines[1:] {
		if strings.TrimSpace(l) != "" {
			prefixLen := len(l) - len(strings.TrimLeft(l, " \t"))
			if prefixLen > 0 {
				indent = l[:prefixLen]
			}
			break
		}
	}

	// Track which keys in upd have been updated in-place
	written := make(map[string]bool)
	result := make([]string, 0, len(blockLines)+len(upd))

	insertIdx := -1
	for _, line := range blockLines {
		trimmed := strings.TrimSpace(line)
		key, _, ok := parseCueLine(trimmed)
		if ok {
			if vals, exists := upd[key]; exists {
				if !written[key] {
					if len(vals) > 0 {
						result = append(result, formatCueLine(indent, key, vals))
					}
					written[key] = true
				}
				// Skip duplicate old lines for the same updated key
				continue
			}
		}
		if insertIdx == -1 && strings.HasPrefix(strings.ToUpper(trimmed), "INDEX ") {
			insertIdx = len(result)
		}
		result = append(result, line)
	}

	// Collect any new keys not previously present in the block
	var newLines []string
	// Stable ordering: TargetFields first, then any custom keys (e.g. TAGGER_STATUS)
	orderedKeys := make([]string, 0, len(upd))
	for _, k := range model.TargetFields {
		if _, ok := upd[k]; ok && !written[k] {
			orderedKeys = append(orderedKeys, k)
		}
	}
	for k := range upd {
		if !written[k] && !containsStr(orderedKeys, k) {
			orderedKeys = append(orderedKeys, k)
		}
	}
	for _, k := range orderedKeys {
		vals := upd[k]
		if len(vals) > 0 {
			newLines = append(newLines, formatCueLine(indent, k, vals))
		}
	}

	if len(newLines) == 0 {
		return result
	}
	if insertIdx == -1 {
		return append(result, newLines...)
	}

	// Insert new tag lines right before the first INDEX line
	final := make([]string, 0, len(result)+len(newLines))
	final = append(final, result[:insertIdx]...)
	final = append(final, newLines...)
	final = append(final, result[insertIdx:]...)
	return final
}

func formatCueLine(indent, key string, vals []string) string {
	joined := strings.Join(vals, "; ")
	escaped := strings.ReplaceAll(joined, `"`, `\"`)
	switch key {
	case "PERFORMER", "TITLE":
		return fmt.Sprintf(`%s%s "%s"`, indent, key, escaped)
	default:
		return fmt.Sprintf(`%sREM %s "%s"`, indent, key, escaped)
	}
}

func parseCueLine(trimmed string) (key string, val string, ok bool) {
	upper := strings.ToUpper(trimmed)
	switch {
	case strings.HasPrefix(upper, "TITLE "):
		return "TITLE", unquoteCue(strings.TrimSpace(trimmed[6:])), true
	case strings.HasPrefix(upper, "PERFORMER "):
		return "PERFORMER", unquoteCue(strings.TrimSpace(trimmed[10:])), true
	case strings.HasPrefix(upper, "REM "):
		rest := strings.TrimSpace(trimmed[4:])
		idx := strings.IndexAny(rest, " \t")
		if idx <= 0 {
			return "", "", false
		}
		k := strings.ToUpper(rest[:idx])
		v := unquoteCue(strings.TrimSpace(rest[idx+1:]))
		return k, v, true
	default:
		return "", "", false
	}
}

func mergeCueTag(tags model.TagSet, key, val string) {
	if val == "" {
		return
	}
	parts := splitMultiValue(val)
	existing := tags.Get(key)
	existing = append(existing, parts...)
	tags.Set(key, existing)
}

func splitMultiValue(val string) []string {
	rawParts := strings.Split(val, ";")
	out := make([]string, 0, len(rawParts))
	for _, p := range rawParts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func unquoteCue(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = s[1 : len(s)-1]
		s = strings.ReplaceAll(s, `\"`, `"`)
	}
	return strings.TrimSpace(s)
}

func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Split(s, "\n")
}

func containsStr(slice []string, target string) bool {
	for _, s := range slice {
		if s == target {
			return true
		}
	}
	return false
}
