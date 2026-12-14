package model

import (
	"slices"
	"strings"
	"time"
)

// TargetFields are the credit/metadata fields compared and updated by flac_tagger.
var TargetFields = []string{
	"COMPOSER",
	"ARRANGER",
	"LYRICIST",
	"PERFORMER",
	"REMIXER",
	"DATE",
	"COMMENT",
}

type ReviewStatus string

const (
	StatusPending  ReviewStatus = "pending"
	StatusApproved ReviewStatus = "approved"
	StatusRejected ReviewStatus = "rejected"
	StatusHold     ReviewStatus = "hold"
	StatusApplied  ReviewStatus = "applied"
)

type Confidence string

const (
	ConfidenceHigh   Confidence = "high"
	ConfidenceMedium Confidence = "medium"
	ConfidenceLow    Confidence = "low"
)

// TagSet stores multi-value Vorbis Comment fields (uppercase keys).
type TagSet map[string][]string

func (t TagSet) Get(key string) []string {
	if t == nil {
		return nil
	}
	return slices.Clone(t[strings.ToUpper(key)])
}

func (t TagSet) First(key string) string {
	vals := t.Get(key)
	if len(vals) == 0 {
		return ""
	}
	return vals[0]
}

func (t TagSet) Joined(key string) string {
	return strings.Join(t.Get(key), "; ")
}

func (t TagSet) Set(key string, values []string) {
	k := strings.ToUpper(strings.TrimSpace(key))
	if k == "" {
		return
	}
	cleaned := make([]string, 0, len(values))
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v != "" && !slices.Contains(cleaned, v) {
			cleaned = append(cleaned, v)
		}
	}
	if len(cleaned) == 0 {
		delete(t, k)
		return
	}
	t[k] = cleaned
}

func (t TagSet) Clone() TagSet {
	out := make(TagSet, len(t))
	for k, v := range t {
		out[k] = slices.Clone(v)
	}
	return out
}

type Album struct {
	ID          int64
	Key         string // Unique key: FLAC file path (for embedded CUE) or directory path (for split FLACs)
	Title       string
	Artist      string
	Genre       string
	Date        string
	DirPath     string
	HasCueSheet bool
	TrackCount  int
	Status      ReviewStatus
	UpdatedAt   time.Time
}

type Track struct {
	ID           int64
	AlbumID      int64
	FilePath     string
	HasCueSheet  bool
	TrackNumber  int // 1-based track number
	Title        string
	Artist       string
	Tags         TagSet
	Status       ReviewStatus
	SelectedCand int // 1-based candidate index selected by user
}

// TrackProposal represents an LLM-extracted candidate for a single track.
type TrackProposal struct {
	TrackID      int64
	TrackNumber  int
	CandidateIdx int
	Proposed     TagSet
	Confidence   Confidence
	EvidenceURLs []string
	Notes        string
	ModelName    string
	CreatedAt    time.Time
}

type FieldDiff struct {
	Field    string
	Current  []string
	Proposed []string
	Changed  bool
}

type BackupRecord struct {
	ID          int64
	BatchID     string
	FilePath    string
	RawTagsJSON string
	RawCueSheet string
	CreatedAt   time.Time
	Restored    bool
}
