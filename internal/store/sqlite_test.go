package store

import (
	"path/filepath"
	"testing"

	"github.com/letwir/flac_tagger/internal/model"
)

func TestStoreLifecycleAndBackup(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	unchanged, err := st.IsFileUnchanged(`M:\Music\album\a.flac`, 1000, 2048)
	if err != nil || unchanged {
		t.Fatalf("expected new file to be changed, got unchanged=%v err=%v", unchanged, err)
	}
	if err := st.MarkFileScanned(`M:\Music\album\a.flac`, 1000, 2048, true); err != nil {
		t.Fatalf("mark scanned: %v", err)
	}
	unchanged, err = st.IsFileUnchanged(`M:\Music\album\a.flac`, 1000, 2048)
	if err != nil || !unchanged {
		t.Fatalf("expected file to be unchanged, got unchanged=%v err=%v", unchanged, err)
	}

	albID, err := st.UpsertAlbum(model.Album{
		Key:         `M:\Music\album\a.flac`,
		Title:       "Test Album",
		Artist:      "Test Artist",
		HasCueSheet: true,
	})
	if err != nil {
		t.Fatalf("upsert album: %v", err)
	}

	trID, err := st.UpsertTrack(model.Track{
		AlbumID:     albID,
		FilePath:    `M:\Music\album\a.flac`,
		HasCueSheet: true,
		TrackNumber: 1,
		Title:       "Track 1",
		Tags:        model.TagSet{"COMPOSER": {"Alice"}},
	})
	if err != nil {
		t.Fatalf("upsert track: %v", err)
	}

	if err := st.SaveProposal(model.TrackProposal{
		TrackID:      trID,
		TrackNumber:  1,
		CandidateIdx: 1,
		Proposed:     model.TagSet{"COMPOSER": {"Alice", "Bob"}},
		Confidence:   model.ConfidenceHigh,
		ModelName:    "qwen4",
	}); err != nil {
		t.Fatalf("save proposal: %v", err)
	}

	props, err := st.GetProposalsByTrack(trID)
	if err != nil || len(props) != 1 {
		t.Fatalf("expected 1 proposal, got %d err=%v", len(props), err)
	}

	if err := st.SaveBackup("batch-1", `M:\Music\album\a.flac`, model.TagSet{"ALBUM": {"Test Album"}}, "REM TEST"); err != nil {
		t.Fatalf("save backup: %v", err)
	}
	batch, err := st.GetLatestUnrestoredBatch()
	if err != nil || len(batch) != 1 || batch[0].RawCueSheet != "REM TEST" {
		t.Fatalf("unexpected backup batch: %+v err=%v", batch, err)
	}
	if err := st.MarkBatchRestored("batch-1"); err != nil {
		t.Fatalf("mark restored: %v", err)
	}
	batch2, err := st.GetLatestUnrestoredBatch()
	if err != nil || len(batch2) != 0 {
		t.Fatalf("expected no unrestored batches, got %d err=%v", len(batch2), err)
	}
}
