package llm

import (
	"testing"

	"github.com/letwir/flac_tagger/internal/model"
)

func TestParseAlbumProposalJSON(t *testing.T) {
	tracks := []model.Track{
		{ID: 10, TrackNumber: 1, Title: "Song 1"},
		{ID: 11, TrackNumber: 2, Title: "Song 2"},
	}
	raw := `{
  "tracks": [
    {
      "track_number": 1,
      "composer": ["山田太郎", "鈴木一郎"],
      "arranger": ["佐藤花子"],
      "lyricist": ["高橋健"],
      "performer": ["Test Artist"],
      "remixer": [],
      "date": "2024-05-01",
      "confidence": "high",
      "evidence_urls": ["https://example.com/official"],
      "notes": "公式ディスコグラフィより確認"
    },
    {
      "track_number": 2,
      "composer": [],
      "arranger": [],
      "lyricist": [],
      "performer": [],
      "remixer": [],
      "date": "",
      "confidence": "low",
      "evidence_urls": [],
      "notes": "情報不足のためHOLD推奨"
    }
  ]
}`

	props, err := ParseAlbumProposalJSON(raw, tracks, "qwen4")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(props) != 2 {
		t.Fatalf("expected 2 proposals, got %d", len(props))
	}
	if props[0].TrackID != 10 || props[0].Confidence != model.ConfidenceHigh {
		t.Errorf("unexpected track 1 proposal: %+v", props[0])
	}
	if got := props[0].Proposed.Joined("COMPOSER"); got != "山田太郎; 鈴木一郎" {
		t.Errorf("unexpected composer: %q", got)
	}
	if props[1].Confidence != model.ConfidenceLow {
		t.Errorf("expected low confidence for track 2, got %q", props[1].Confidence)
	}
}

func TestPickBestModel(t *testing.T) {
	avail := []string{"llama3.2:latest", "qwen2.5:14b", "qwen4:32b-instruct"}

	got, err := PickBestModel("auto", avail)
	if err != nil || got != "qwen4:32b-instruct" {
		t.Fatalf("expected qwen4:32b-instruct for auto, got %q err=%v", got, err)
	}

	got, err = PickBestModel("qwen2.5", avail)
	if err != nil || got != "qwen2.5:14b" {
		t.Fatalf("expected prefix match qwen2.5:14b, got %q err=%v", got, err)
	}

	got, err = PickBestModel("", []string{"gemma3:latest"})
	if err != nil || got != "gemma3:latest" {
		t.Fatalf("expected fallback to first model, got %q err=%v", got, err)
	}
}
