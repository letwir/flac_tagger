package flac

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/letwir/flac_tagger/internal/model"
	"github.com/letwir/flac_tagger/internal/store"
)

type ScanStats struct {
	TotalFiles   int
	SkippedFiles int
	ScannedFiles int
	TracksAdded  int
	Errors       int
}

// ScanDirectory incrementally scans rootDir for .flac files and stores albums/tracks in SQLite.
func ScanDirectory(st *store.Store, metaflacPath, rootDir string, limit int, onProgress func(ScanStats, string)) (ScanStats, error) {
	var stats ScanStats

	err := filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			stats.Errors++
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !strings.EqualFold(filepath.Ext(d.Name()), ".flac") {
			return nil
		}
		if limit > 0 && stats.ScannedFiles >= limit {
			return filepath.SkipAll
		}

		stats.TotalFiles++
		fi, err := d.Info()
		if err != nil {
			stats.Errors++
			return nil
		}

		unchanged, err := st.IsFileUnchanged(path, fi.ModTime().Unix(), fi.Size())
		if err == nil && unchanged {
			stats.SkippedFiles++
			return nil
		}

		info, err := ReadTags(metaflacPath, path)
		if err != nil {
			stats.Errors++
			return nil
		}

		dir := filepath.Dir(path)
		if info.CueSheet != nil && len(info.CueSheet.Tracks) > 0 {
			albumTitle := firstNonEmpty(info.CueSheet.AlbumTags.First("TITLE"), info.Tags.First("ALBUM"), filepath.Base(dir))
			albumArtist := firstNonEmpty(info.CueSheet.AlbumTags.First("PERFORMER"), info.Tags.First("ALBUMARTIST"), info.Tags.First("ARTIST"))
			albumGenre := firstNonEmpty(info.CueSheet.AlbumTags.First("GENRE"), info.Tags.First("GENRE"))
			albumDate := firstNonEmpty(info.CueSheet.AlbumTags.First("DATE"), info.Tags.First("DATE"))

			albumID, err := st.UpsertAlbum(model.Album{
				Key:         path,
				Title:       albumTitle,
				Artist:      albumArtist,
				Genre:       albumGenre,
				Date:        albumDate,
				DirPath:     dir,
				HasCueSheet: true,
			})
			if err != nil {
				stats.Errors++
				return nil
			}

			for _, ct := range info.CueSheet.Tracks {
				_, err := st.UpsertTrack(model.Track{
					AlbumID:     albumID,
					FilePath:    path,
					HasCueSheet: true,
					TrackNumber: ct.Number,
					Title:       firstNonEmpty(ct.Title, fmt.Sprintf("Track %02d", ct.Number)),
					Artist:      firstNonEmpty(ct.Tags.First("PERFORMER"), albumArtist),
					Tags:        ct.Tags,
				})
				if err == nil {
					stats.TracksAdded++
				}
			}
			_ = st.MarkFileScanned(path, fi.ModTime().Unix(), fi.Size(), true)
		} else {
			albumTitle := firstNonEmpty(info.Tags.First("ALBUM"), filepath.Base(dir))
			albumArtist := firstNonEmpty(info.Tags.First("ALBUMARTIST"), info.Tags.First("ARTIST"))
			albumGenre := info.Tags.First("GENRE")
			albumDate := info.Tags.First("DATE")

			albumID, err := st.UpsertAlbum(model.Album{
				Key:         dir,
				Title:       albumTitle,
				Artist:      albumArtist,
				Genre:       albumGenre,
				Date:        albumDate,
				DirPath:     dir,
				HasCueSheet: false,
			})
			if err != nil {
				stats.Errors++
				return nil
			}

			trackNum := parseTrackNumber(info.Tags.First("TRACKNUMBER"))
			_, err = st.UpsertTrack(model.Track{
				AlbumID:     albumID,
				FilePath:    path,
				HasCueSheet: false,
				TrackNumber: trackNum,
				Title:       firstNonEmpty(info.Tags.First("TITLE"), strings.TrimSuffix(d.Name(), filepath.Ext(d.Name()))),
				Artist:      firstNonEmpty(info.Tags.First("ARTIST"), info.Tags.First("PERFORMER"), albumArtist),
				Tags:        info.Tags,
			})
			if err == nil {
				stats.TracksAdded++
			}
			_ = st.MarkFileScanned(path, fi.ModTime().Unix(), fi.Size(), false)
		}

		stats.ScannedFiles++
		if onProgress != nil {
			onProgress(stats, path)
		}
		return nil
	})

	return stats, err
}

func parseTrackNumber(raw string) int {
	raw = strings.TrimSpace(raw)
	if idx := strings.IndexByte(raw, '/'); idx > 0 {
		raw = raw[:idx]
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 1
	}
	return n
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
