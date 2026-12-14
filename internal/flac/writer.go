package flac

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/letwir/flac_tagger/internal/model"
)

// WriteMultiValueTags updates only the specified keys in a 1-track-1-file FLAC using
// multi-value Vorbis Comments (multiple KEY=VALUE entries, which foobar2000 displays as "; ").
func WriteMultiValueTags(metaflacPath, filePath string, updates model.TagSet) error {
	if len(updates) == 0 {
		return nil
	}
	if metaflacPath == "" {
		metaflacPath = "metaflac"
	}

	args := []string{"--no-utf8-convert"}
	var importBuf bytes.Buffer
	for key, vals := range updates {
		k := strings.ToUpper(strings.TrimSpace(key))
		if k == "" {
			continue
		}
		args = append(args, "--remove-tag="+k)
		for _, v := range vals {
			v = strings.TrimSpace(v)
			if v != "" {
				importBuf.WriteString(k)
				importBuf.WriteByte('=')
				importBuf.WriteString(v)
				importBuf.WriteByte('\n')
			}
		}
	}
	if importBuf.Len() > 0 {
		args = append(args, "--import-tags-from=-")
	}
	args = append(args, filePath)

	cmd := exec.Command(metaflacPath, args...)
	cmd.Stdin = &importBuf
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("metaflac write failed for %s: %w (%s)", filePath, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// RestoreAllTags replaces all Vorbis Comments in a 1-track-1-file FLAC with the exact backup snapshot,
// ensuring any newly added tags (such as TAGGER_STATUS=HOLD) are completely removed on Undo.
func RestoreAllTags(metaflacPath, filePath string, originalTags model.TagSet) error {
	if metaflacPath == "" {
		metaflacPath = "metaflac"
	}
	var importBuf bytes.Buffer
	for key, vals := range originalTags {
		k := strings.ToUpper(strings.TrimSpace(key))
		if k == "" {
			continue
		}
		for _, v := range vals {
			v = strings.TrimSpace(v)
			if v != "" {
				importBuf.WriteString(k)
				importBuf.WriteByte('=')
				importBuf.WriteString(v)
				importBuf.WriteByte('\n')
			}
		}
	}

	args := []string{"--no-utf8-convert", "--remove-all-tags"}
	if importBuf.Len() > 0 {
		args = append(args, "--import-tags-from=-")
	}
	args = append(args, filePath)

	cmd := exec.Command(metaflacPath, args...)
	cmd.Stdin = &importBuf
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("metaflac restore failed for %s: %w (%s)", filePath, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// WriteCueSheet replaces the embedded CUESHEET Vorbis Comment in a FLAC file safely
// using a temporary file for --set-tag-from-file so newlines are preserved intact.
func WriteCueSheet(metaflacPath, filePath, newCueSheet string) error {
	if metaflacPath == "" {
		metaflacPath = "metaflac"
	}
	tmp, err := os.CreateTemp("", "flac-tagger-cue-*.cue")
	if err != nil {
		return fmt.Errorf("create temp cue file: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if _, err := tmp.WriteString(newCueSheet); err != nil {
		tmp.Close()
		return fmt.Errorf("write temp cue file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp cue file: %w", err)
	}

	cmd := exec.Command(
		metaflacPath,
		"--no-utf8-convert",
		"--remove-tag=CUESHEET",
		"--set-tag-from-file=CUESHEET="+tmpPath,
		filePath,
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("metaflac cuesheet write failed for %s: %w (%s)", filePath, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
