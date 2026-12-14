package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/letwir/flac_tagger/internal/model"
	_ "modernc.org/sqlite"
)

type Store struct {
	db *sql.DB
}

func Open(dbPath string) (*Store, error) {
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}
	db.SetMaxOpenConns(1)

	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) migrate() error {
	schema := `
PRAGMA journal_mode = WAL;
PRAGMA foreign_keys = ON;

CREATE TABLE IF NOT EXISTS scanned_files (
	file_path    TEXT PRIMARY KEY,
	mtime_unix   INTEGER NOT NULL,
	size_bytes   INTEGER NOT NULL,
	has_cuesheet INTEGER NOT NULL DEFAULT 0,
	scanned_at   DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS albums (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	album_key    TEXT UNIQUE NOT NULL,
	title        TEXT NOT NULL DEFAULT '',
	artist       TEXT NOT NULL DEFAULT '',
	genre        TEXT NOT NULL DEFAULT '',
	date         TEXT NOT NULL DEFAULT '',
	dir_path     TEXT NOT NULL DEFAULT '',
	has_cuesheet INTEGER NOT NULL DEFAULT 0,
	status       TEXT NOT NULL DEFAULT 'pending',
	updated_at   DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS tracks (
	id            INTEGER PRIMARY KEY AUTOINCREMENT,
	album_id      INTEGER NOT NULL REFERENCES albums(id) ON DELETE CASCADE,
	file_path     TEXT NOT NULL,
	has_cuesheet  INTEGER NOT NULL DEFAULT 0,
	track_number  INTEGER NOT NULL DEFAULT 1,
	title         TEXT NOT NULL DEFAULT '',
	artist        TEXT NOT NULL DEFAULT '',
	tags_json     TEXT NOT NULL DEFAULT '{}',
	status        TEXT NOT NULL DEFAULT 'pending',
	selected_cand INTEGER NOT NULL DEFAULT 1,
	UNIQUE(file_path, track_number)
);

CREATE TABLE IF NOT EXISTS proposals (
	id             INTEGER PRIMARY KEY AUTOINCREMENT,
	track_id       INTEGER NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
	candidate_idx  INTEGER NOT NULL DEFAULT 1,
	proposed_json  TEXT NOT NULL DEFAULT '{}',
	confidence     TEXT NOT NULL DEFAULT 'low',
	evidence_json  TEXT NOT NULL DEFAULT '[]',
	notes          TEXT NOT NULL DEFAULT '',
	model_name     TEXT NOT NULL DEFAULT '',
	created_at     DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	UNIQUE(track_id, candidate_idx)
);

CREATE TABLE IF NOT EXISTS backups (
	id            INTEGER PRIMARY KEY AUTOINCREMENT,
	batch_id      TEXT NOT NULL,
	file_path     TEXT NOT NULL,
	raw_tags_json TEXT NOT NULL DEFAULT '{}',
	raw_cuesheet  TEXT NOT NULL DEFAULT '',
	created_at    DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	restored      INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_tracks_album_id ON tracks(album_id);
CREATE INDEX IF NOT EXISTS idx_proposals_track_id ON proposals(track_id);
CREATE INDEX IF NOT EXISTS idx_albums_title ON albums(title);
CREATE INDEX IF NOT EXISTS idx_albums_artist ON albums(artist);
`
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}
	// Idempotent migration for existing databases created before selected_cand was added
	_, _ = s.db.Exec(`ALTER TABLE tracks ADD COLUMN selected_cand INTEGER NOT NULL DEFAULT 1`)
	return nil
}

func (s *Store) IsFileUnchanged(filePath string, mtimeUnix, sizeBytes int64) (bool, error) {
	var m, sz int64
	err := s.db.QueryRow(
		`SELECT mtime_unix, size_bytes FROM scanned_files WHERE file_path = ?`,
		filePath,
	).Scan(&m, &sz)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return m == mtimeUnix && sz == sizeBytes, nil
}

func (s *Store) MarkFileScanned(filePath string, mtimeUnix, sizeBytes int64, hasCue bool) error {
	cueInt := 0
	if hasCue {
		cueInt = 1
	}
	_, err := s.db.Exec(`
		INSERT INTO scanned_files (file_path, mtime_unix, size_bytes, has_cuesheet, scanned_at)
		VALUES (?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(file_path) DO UPDATE SET
			mtime_unix = excluded.mtime_unix,
			size_bytes = excluded.size_bytes,
			has_cuesheet = excluded.has_cuesheet,
			scanned_at = CURRENT_TIMESTAMP
	`, filePath, mtimeUnix, sizeBytes, cueInt)
	return err
}

func (s *Store) UpsertAlbum(a model.Album) (int64, error) {
	cueInt := 0
	if a.HasCueSheet {
		cueInt = 1
	}
	status := string(a.Status)
	if status == "" {
		status = string(model.StatusPending)
	}
	_, err := s.db.Exec(`
		INSERT INTO albums (album_key, title, artist, genre, date, dir_path, has_cuesheet, status, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(album_key) DO UPDATE SET
			title = excluded.title,
			artist = excluded.artist,
			genre = excluded.genre,
			date = excluded.date,
			dir_path = excluded.dir_path,
			has_cuesheet = excluded.has_cuesheet,
			updated_at = CURRENT_TIMESTAMP
	`, a.Key, a.Title, a.Artist, a.Genre, a.Date, a.DirPath, cueInt, status)
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.db.QueryRow(`SELECT id FROM albums WHERE album_key = ?`, a.Key).Scan(&id)
	return id, err
}

func (s *Store) UpsertTrack(t model.Track) (int64, error) {
	cueInt := 0
	if t.HasCueSheet {
		cueInt = 1
	}
	status := string(t.Status)
	if status == "" {
		status = string(model.StatusPending)
	}
	tagsBytes, err := json.Marshal(t.Tags)
	if err != nil {
		return 0, err
	}
	_, err = s.db.Exec(`
		INSERT INTO tracks (album_id, file_path, has_cuesheet, track_number, title, artist, tags_json, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(file_path, track_number) DO UPDATE SET
			album_id = excluded.album_id,
			has_cuesheet = excluded.has_cuesheet,
			title = excluded.title,
			artist = excluded.artist,
			tags_json = excluded.tags_json
	`, t.AlbumID, t.FilePath, cueInt, t.TrackNumber, t.Title, t.Artist, string(tagsBytes), status)
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.db.QueryRow(
		`SELECT id FROM tracks WHERE file_path = ? AND track_number = ?`,
		t.FilePath, t.TrackNumber,
	).Scan(&id)
	return id, err
}

type GenreCount struct {
	Genre string
	Count int
}

func (s *Store) ListGenres(onlyPending bool) ([]GenreCount, error) {
	query := `
		SELECT COALESCE(NULLIF(TRIM(a.genre), ''), '(未設定)') AS g, COUNT(DISTINCT a.id) AS cnt
		FROM albums a
	`
	if onlyPending {
		query += `
		WHERE EXISTS (
			SELECT 1 FROM tracks t
			WHERE t.album_id = a.id AND t.status IN ('pending', 'hold')
		)
		`
	}
	query += ` GROUP BY g ORDER BY cnt DESC, g ASC`

	rows, err := s.db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []GenreCount
	for rows.Next() {
		var gc GenreCount
		if err := rows.Scan(&gc.Genre, &gc.Count); err != nil {
			return nil, err
		}
		out = append(out, gc)
	}
	return out, rows.Err()
}

func (s *Store) ListAlbumsFiltered(filter, genre string, onlyPending bool, limit int) ([]model.Album, error) {
	if limit <= 0 {
		limit = 2000
	}
	filter = strings.TrimSpace(strings.ToLower(filter))
	genre = strings.TrimSpace(genre)

	var where []string
	var args []any

	if onlyPending {
		where = append(where, `EXISTS (SELECT 1 FROM tracks t2 WHERE t2.album_id = a.id AND t2.status IN ('pending', 'hold'))`)
	}
	if genre != "" {
		if genre == "(未設定)" {
			where = append(where, `TRIM(a.genre) = ''`)
		} else {
			where = append(where, `a.genre = ?`)
			args = append(args, genre)
		}
	}
	if filter != "" {
		like := "%" + filter + "%"
		where = append(where, `(LOWER(a.title) LIKE ? OR LOWER(a.artist) LIKE ? OR LOWER(a.genre) LIKE ? OR LOWER(a.status) LIKE ?)`)
		args = append(args, like, like, like, like)
	}

	q := `
		SELECT a.id, a.album_key, a.title, a.artist, a.genre, a.date, a.dir_path, a.has_cuesheet, a.status,
		       COUNT(t.id) AS track_count
		FROM albums a
		LEFT JOIN tracks t ON t.album_id = a.id
	`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " GROUP BY a.id ORDER BY a.artist, a.title LIMIT ?"
	args = append(args, limit)

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.Album
	for rows.Next() {
		var a model.Album
		var hasCue int
		var status string
		if err := rows.Scan(&a.ID, &a.Key, &a.Title, &a.Artist, &a.Genre, &a.Date, &a.DirPath, &hasCue, &status, &a.TrackCount); err != nil {
			return nil, err
		}
		a.HasCueSheet = hasCue != 0
		a.Status = model.ReviewStatus(status)
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) ListAlbums(filter string, limit int) ([]model.Album, error) {
	return s.ListAlbumsFiltered(filter, "", false, limit)
}

func (s *Store) ListTracksByAlbum(albumID int64) ([]model.Track, error) {
	rows, err := s.db.Query(`
		SELECT id, album_id, file_path, has_cuesheet, track_number, title, artist, tags_json, status, selected_cand
		FROM tracks
		WHERE album_id = ?
		ORDER BY track_number, file_path
	`, albumID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.Track
	for rows.Next() {
		var t model.Track
		var hasCue int
		var tagsJSON, status string
		if err := rows.Scan(&t.ID, &t.AlbumID, &t.FilePath, &hasCue, &t.TrackNumber, &t.Title, &t.Artist, &tagsJSON, &status, &t.SelectedCand); err != nil {
			return nil, err
		}
		if t.SelectedCand <= 0 {
			t.SelectedCand = 1
		}
		t.HasCueSheet = hasCue != 0
		t.Status = model.ReviewStatus(status)
		t.Tags = make(model.TagSet)
		if err := json.Unmarshal([]byte(tagsJSON), &t.Tags); err != nil {
			return nil, fmt.Errorf("unmarshal tags_json for track %d: %w", t.ID, err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) SelectCandidate(trackID int64, candIdx int) error {
	if candIdx <= 0 {
		candIdx = 1
	}
	_, err := s.db.Exec(`UPDATE tracks SET selected_cand = ? WHERE id = ?`, candIdx, trackID)
	return err
}

func (s *Store) SaveProposal(p model.TrackProposal) error {
	if p.CandidateIdx <= 0 {
		p.CandidateIdx = 1
	}
	propBytes, err := json.Marshal(p.Proposed)
	if err != nil {
		return err
	}
	evBytes, err := json.Marshal(p.EvidenceURLs)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`
		INSERT INTO proposals (track_id, candidate_idx, proposed_json, confidence, evidence_json, notes, model_name, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(track_id, candidate_idx) DO UPDATE SET
			proposed_json = excluded.proposed_json,
			confidence = excluded.confidence,
			evidence_json = excluded.evidence_json,
			notes = excluded.notes,
			model_name = excluded.model_name,
			created_at = CURRENT_TIMESTAMP
	`, p.TrackID, p.CandidateIdx, string(propBytes), string(p.Confidence), string(evBytes), p.Notes, p.ModelName)
	return err
}

func (s *Store) GetProposalsByTrack(trackID int64) ([]model.TrackProposal, error) {
	rows, err := s.db.Query(`
		SELECT track_id, candidate_idx, proposed_json, confidence, evidence_json, notes, model_name
		FROM proposals
		WHERE track_id = ?
		ORDER BY candidate_idx
	`, trackID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.TrackProposal
	for rows.Next() {
		var p model.TrackProposal
		var propJSON, evJSON, conf string
		if err := rows.Scan(&p.TrackID, &p.CandidateIdx, &propJSON, &conf, &evJSON, &p.Notes, &p.ModelName); err != nil {
			return nil, err
		}
		p.Confidence = model.Confidence(conf)
		p.Proposed = make(model.TagSet)
		_ = json.Unmarshal([]byte(propJSON), &p.Proposed)
		_ = json.Unmarshal([]byte(evJSON), &p.EvidenceURLs)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) UpdateTrackStatus(trackID int64, status model.ReviewStatus) error {
	_, err := s.db.Exec(`UPDATE tracks SET status = ? WHERE id = ?`, string(status), trackID)
	return err
}

func (s *Store) UpdateAlbumStatus(albumID int64, status model.ReviewStatus) error {
	_, err := s.db.Exec(`UPDATE albums SET status = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, string(status), albumID)
	return err
}

func (s *Store) SaveBackup(batchID, filePath string, rawTags model.TagSet, rawCue string) error {
	tagsBytes, err := json.Marshal(rawTags)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`
		INSERT INTO backups (batch_id, file_path, raw_tags_json, raw_cuesheet, created_at, restored)
		VALUES (?, ?, ?, ?, ?, 0)
	`, batchID, filePath, string(tagsBytes), rawCue, time.Now().UTC())
	return err
}

func (s *Store) GetLatestUnrestoredBatch() ([]model.BackupRecord, error) {
	var batchID string
	err := s.db.QueryRow(`
		SELECT batch_id FROM backups WHERE restored = 0 ORDER BY id DESC LIMIT 1
	`).Scan(&batchID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	rows, err := s.db.Query(`
		SELECT id, batch_id, file_path, raw_tags_json, raw_cuesheet, restored
		FROM backups
		WHERE batch_id = ? AND restored = 0
		ORDER BY id DESC
	`, batchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.BackupRecord
	for rows.Next() {
		var r model.BackupRecord
		var restored int
		if err := rows.Scan(&r.ID, &r.BatchID, &r.FilePath, &r.RawTagsJSON, &r.RawCueSheet, &restored); err != nil {
			return nil, err
		}
		r.Restored = restored != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) MarkBatchRestored(batchID string) error {
	_, err := s.db.Exec(`UPDATE backups SET restored = 1 WHERE batch_id = ?`, batchID)
	return err
}
