package flac

import (
	"bytes"
	"fmt"
	"os/exec"
	"strings"

	"github.com/letwir/flac_tagger/internal/model"
)

// FlacFileInfo holds the parsed Vorbis Comments and optional embedded CUESHEET.
type FlacFileInfo struct {
	FilePath    string
	Tags        model.TagSet
	RawCueSheet string
	CueSheet    *CueSheet
}

// ReadTags invokes metaflac --export-tags-to=- to read UTF-8 Vorbis Comments safely
// without loading large audio streams into memory.
func ReadTags(metaflacPath, filePath string) (*FlacFileInfo, error) {
	if metaflacPath == "" {
		metaflacPath = "metaflac"
	}
	cmd := exec.Command(metaflacPath, "--no-utf8-convert", "--export-tags-to=-", filePath)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("metaflac read failed for %s: %w (%s)", filePath, err, strings.TrimSpace(stderr.String()))
	}

	tags, rawCue := ParseVorbisExport(stdout.String())
	info := &FlacFileInfo{
		FilePath:    filePath,
		Tags:        tags,
		RawCueSheet: rawCue,
	}
	if strings.TrimSpace(rawCue) != "" {
		info.CueSheet = ParseCueSheet(rawCue)
	}
	return info, nil
}

// ParseVorbisExport parses metaflac --export-tags-to=- output.
// Note: CUESHEET values contain embedded newlines, so lines without '=' or starting with
// whitespace/CUE keywords are appended to the active CUESHEET tag.
func ParseVorbisExport(raw string) (model.TagSet, string) {
	tags := make(model.TagSet)
	var rawCueBuilder strings.Builder
	inCueSheet := false

	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	for _, line := range lines {
		if inCueSheet {
			if isNewVorbisKeyLine(line) {
				inCueSheet = false
			} else {
				rawCueBuilder.WriteString("\n")
				rawCueBuilder.WriteString(line)
				continue
			}
		}

		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		key := strings.ToUpper(strings.TrimSpace(line[:eq]))
		val := line[eq+1:]

		if key == "CUESHEET" {
			inCueSheet = true
			rawCueBuilder.Reset()
			rawCueBuilder.WriteString(val)
			continue
		}

		existing := tags.Get(key)
		existing = append(existing, strings.TrimSpace(val))
		tags.Set(key, existing)
	}

	return tags, strings.TrimRight(rawCueBuilder.String(), "\n")
}

func isNewVorbisKeyLine(line string) bool {
	eq := strings.IndexByte(line, '=')
	if eq <= 0 {
		return false
	}
	candidate := line[:eq]
	for i := 0; i < len(candidate); i++ {
		c := candidate[i]
		isAlpha := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
		isDigit := c >= '0' && c <= '9'
		isAllowed := isAlpha || isDigit || c == '_' || c == '-' || c == ' '
		if !isAllowed {
			return false
		}
	}
	// CUE lines like `REM COMMENT "ExactAudioCopy v1.0"` don't have `=`,
	// and indented lines belong to the CUE sheet.
	if strings.HasPrefix(candidate, " ") || strings.HasPrefix(candidate, "\t") {
		return false
	}
	return true
}
