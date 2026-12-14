package flac

import (
	"strings"
	"testing"

	"github.com/letwir/flac_tagger/internal/model"
)

const sampleCue = `REM GENRE Anime
REM DATE 2024
PERFORMER "Test Artist"
TITLE "Test Album"
FILE "album.flac" WAVE
  TRACK 01 AUDIO
    TITLE "First Song"
    PERFORMER "Test Artist"
    REM COMPOSER "Old Composer"
    INDEX 01 00:00:00
  TRACK 02 AUDIO
    TITLE "Second Song"
    INDEX 00 03:45:00
    INDEX 01 03:47:12`

func TestParseAndUpdateCueSheetLossless(t *testing.T) {
	cs := ParseCueSheet(sampleCue)
	if len(cs.Tracks) != 2 {
		t.Fatalf("expected 2 tracks, got %d", len(cs.Tracks))
	}
	if cs.Tracks[0].Title != "First Song" {
		t.Fatalf("unexpected track 1 title: %q", cs.Tracks[0].Title)
	}
	if got := cs.Tracks[0].Tags.Joined("COMPOSER"); got != "Old Composer" {
		t.Fatalf("unexpected composer: %q", got)
	}

	upd1 := make(model.TagSet)
	upd1.Set("COMPOSER", []string{"Composer A", "Composer B"})
	upd1.Set("ARRANGER", []string{"Arranger X"})

	upd2 := make(model.TagSet)
	upd2.Set("TAGGER_STATUS", []string{"HOLD"})

	updated := UpdateCueSheet(sampleCue, map[int]model.TagSet{
		1: upd1,
		2: upd2,
	})

	// Ensure INDEX lines are preserved verbatim
	if !strings.Contains(updated, "    INDEX 01 00:00:00") {
		t.Errorf("track 1 INDEX lost:\n%s", updated)
	}
	if !strings.Contains(updated, "    INDEX 00 03:45:00") || !strings.Contains(updated, "    INDEX 01 03:47:12") {
		t.Errorf("track 2 INDEX lost:\n%s", updated)
	}
	if !strings.Contains(updated, `    REM COMPOSER "Composer A; Composer B"`) {
		t.Errorf("expected updated COMPOSER:\n%s", updated)
	}
	if !strings.Contains(updated, `    REM ARRANGER "Arranger X"`) {
		t.Errorf("expected inserted ARRANGER:\n%s", updated)
	}
	if !strings.Contains(updated, `    REM TAGGER_STATUS "HOLD"`) {
		t.Errorf("expected HOLD tag on track 2:\n%s", updated)
	}

	// Re-parse updated CUE and verify multi-value split
	cs2 := ParseCueSheet(updated)
	if got := cs2.Tracks[0].Tags.Get("COMPOSER"); len(got) != 2 || got[0] != "Composer A" || got[1] != "Composer B" {
		t.Errorf("re-parsed COMPOSER mismatch: %#v", got)
	}
	if got := cs2.Tracks[1].Tags.First("TAGGER_STATUS"); got != "HOLD" {
		t.Errorf("re-parsed HOLD mismatch: %q", got)
	}
}

func TestParseVorbisExportWithCueSheet(t *testing.T) {
	raw := "ALBUM=Test Album\nCOMPOSER=Alice\nCOMPOSER=Bob\nCUESHEET=" + sampleCue + "\nDATE=2024\n"
	tags, rawCue := ParseVorbisExport(raw)
	if got := tags.Get("COMPOSER"); len(got) != 2 || got[0] != "Alice" || got[1] != "Bob" {
		t.Fatalf("expected multi-value COMPOSER, got %#v", got)
	}
	if got := tags.First("DATE"); got != "2024" {
		t.Fatalf("expected DATE=2024 after CUESHEET, got %q", got)
	}
	if !strings.Contains(rawCue, `TRACK 02 AUDIO`) {
		t.Fatalf("expected CUESHEET content, got %q", rawCue)
	}
}
