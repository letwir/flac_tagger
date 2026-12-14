package apply

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/letwir/flac_tagger/internal/config"
	"github.com/letwir/flac_tagger/internal/diff"
	"github.com/letwir/flac_tagger/internal/flac"
	"github.com/letwir/flac_tagger/internal/model"
	"github.com/letwir/flac_tagger/internal/store"
)

type ApplyResult struct {
	BatchID       string
	FilesModified int
	TracksUpdated int
	TracksHeld    int
}

// ApplyAlbumChanges writes all approved proposals and HOLD tags for the given album's tracks,
// saving a full backup snapshot to SQLite before modifying any file.
func ApplyAlbumChanges(st *store.Store, cfg config.Config, albumID int64) (ApplyResult, error) {
	tracks, err := st.ListTracksByAlbum(albumID)
	if err != nil {
		return ApplyResult{}, err
	}

	batchID := fmt.Sprintf("batch-%d", time.Now().UTC().UnixNano())
	res := ApplyResult{BatchID: batchID}

	// Group updates by file path
	cueUpdates := make(map[string]map[int]model.TagSet)
	fileUpdates := make(map[string]model.TagSet)
	appliedTrackIDs := make([]int64, 0)

	for _, tr := range tracks {
		var upd model.TagSet
		switch tr.Status {
		case model.StatusApproved:
			props, err := st.GetProposalsByTrack(tr.ID)
			if err != nil {
				return res, fmt.Errorf("load proposals for track %d: %w", tr.ID, err)
			}
			if len(props) == 0 {
				continue
			}
			chosen := props[0]
			for _, p := range props {
				if p.CandidateIdx == tr.SelectedCand {
					chosen = p
					break
				}
			}
			upd = diff.SanitizeProposal(tr.Tags, chosen.Proposed)
			// Append COMMENT as multi-value tags without erasing existing COMMENT entries
			if newComments := upd.Get("COMMENT"); len(newComments) > 0 {
				merged := append(tr.Tags.Get("COMMENT"), newComments...)
				upd.Set("COMMENT", merged)
			}
			res.TracksUpdated++
		case model.StatusHold:
			upd = make(model.TagSet)
			upd.Set(cfg.Tags.HoldTagKey, []string{cfg.Tags.HoldTagValue})
			res.TracksHeld++
		default:
			continue
		}

		if len(upd) == 0 {
			continue
		}

		if tr.HasCueSheet {
			if cueUpdates[tr.FilePath] == nil {
				cueUpdates[tr.FilePath] = make(map[int]model.TagSet)
			}
			cueUpdates[tr.FilePath][tr.TrackNumber] = upd
		} else {
			fileUpdates[tr.FilePath] = upd
		}
		appliedTrackIDs = append(appliedTrackIDs, tr.ID)
	}

	// Apply embedded CUESHEET updates
	for filePath, trackMap := range cueUpdates {
		info, err := flac.ReadTags(cfg.MetaflacPath, filePath)
		if err != nil {
			return res, fmt.Errorf("read before backup %s: %w", filePath, err)
		}
		if err := st.SaveBackup(batchID, filePath, info.Tags, info.RawCueSheet); err != nil {
			return res, fmt.Errorf("save backup %s: %w", filePath, err)
		}
		newCue := flac.UpdateCueSheet(info.RawCueSheet, trackMap)
		if err := flac.WriteCueSheet(cfg.MetaflacPath, filePath, newCue); err != nil {
			return res, fmt.Errorf("write cuesheet %s: %w", filePath, err)
		}
		res.FilesModified++
	}

	// Apply 1-track-1-file multi-value Vorbis Comment updates
	for filePath, upd := range fileUpdates {
		info, err := flac.ReadTags(cfg.MetaflacPath, filePath)
		if err != nil {
			return res, fmt.Errorf("read before backup %s: %w", filePath, err)
		}
		if err := st.SaveBackup(batchID, filePath, info.Tags, info.RawCueSheet); err != nil {
			return res, fmt.Errorf("save backup %s: %w", filePath, err)
		}
		if err := flac.WriteMultiValueTags(cfg.MetaflacPath, filePath, upd); err != nil {
			return res, fmt.Errorf("write tags %s: %w", filePath, err)
		}
		res.FilesModified++
	}

	for _, id := range appliedTrackIDs {
		if err := st.UpdateTrackStatus(id, model.StatusApplied); err != nil {
			return res, fmt.Errorf("update track %d status: %w", id, err)
		}
	}
	if res.FilesModified > 0 {
		if err := st.UpdateAlbumStatus(albumID, model.StatusApplied); err != nil {
			return res, fmt.Errorf("update album %d status: %w", albumID, err)
		}
	}

	return res, nil
}

// UndoLatestBatch restores the most recent unrestored backup batch.
func UndoLatestBatch(st *store.Store, metaflacPath string) (int, error) {
	records, err := st.GetLatestUnrestoredBatch()
	if err != nil {
		return 0, err
	}
	if len(records) == 0 {
		return 0, nil
	}

	batchID := records[0].BatchID
	restored := 0
	for _, rec := range records {
		if rec.RawCueSheet != "" {
			if err := flac.WriteCueSheet(metaflacPath, rec.FilePath, rec.RawCueSheet); err != nil {
				return restored, fmt.Errorf("restore cuesheet %s: %w", rec.FilePath, err)
			}
		} else {
			tags := make(model.TagSet)
			if err := json.Unmarshal([]byte(rec.RawTagsJSON), &tags); err != nil {
				return restored, fmt.Errorf("unmarshal backup tags %s: %w", rec.FilePath, err)
			}
			if err := flac.RestoreAllTags(metaflacPath, rec.FilePath, tags); err != nil {
				return restored, fmt.Errorf("restore tags %s: %w", rec.FilePath, err)
			}
		}
		restored++
	}

	if err := st.MarkBatchRestored(batchID); err != nil {
		return restored, err
	}
	return restored, nil
}
