package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/letwir/flac_tagger/internal/config"
	"github.com/letwir/flac_tagger/internal/diff"
	"github.com/letwir/flac_tagger/internal/model"
	"github.com/letwir/flac_tagger/internal/search"
)

type OllamaClient struct {
	httpClient    *http.Client
	cfg           config.OllamaConfig
	resolvedModel string
	useOpenAIAPI  bool
}

func NewOllamaClient(cfg config.OllamaConfig) *OllamaClient {
	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 180 * time.Second
	}
	return &OllamaClient{
		httpClient: &http.Client{Timeout: timeout},
		cfg:        cfg,
	}
}

type chatRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
	Stream   bool          `json:"stream"`
	Format   string        `json:"format"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatResponse struct {
	Message chatMessage `json:"message"`
	Model   string      `json:"model"`
}

type llmAlbumResponse struct {
	Tracks []llmTrackProposal `json:"tracks"`
}

type llmTrackProposal struct {
	TrackNumber  int      `json:"track_number"`
	Composer     []string `json:"composer"`
	Arranger     []string `json:"arranger"`
	Lyricist     []string `json:"lyricist"`
	Performer    []string `json:"performer"`
	Remixer      []string `json:"remixer"`
	Date         string   `json:"date"`
	Comment      []string `json:"comment"`
	Confidence   string   `json:"confidence"`
	EvidenceURLs []string `json:"evidence_urls"`
	Notes        string   `json:"notes"`
}

type tagsResponse struct {
	Models []struct {
		Name string `json:"name"`
	} `json:"models"`
}

type openAIModelsResponse struct {
	Data []struct {
		ID string `json:"id"`
	} `json:"data"`
}

type openAIChatRequest struct {
	Model          string        `json:"model"`
	Messages       []chatMessage `json:"messages"`
	ResponseFormat *struct {
		Type string `json:"type"`
	} `json:"response_format,omitempty"`
}

type openAIChatResponse struct {
	Choices []struct {
		Message chatMessage `json:"message"`
	} `json:"choices"`
}

// ResolveModel queries OpenAI-compatible /v1/models (llama.cpp / llama-server) first,
// then falls back to Ollama's /api/tags endpoint, and picks the best matching model.
func (c *OllamaClient) ResolveModel(ctx context.Context) (string, error) {
	if c.resolvedModel != "" {
		return c.resolvedModel, nil
	}

	base := strings.TrimRight(c.cfg.BaseURL, "/")

	// 1. Try llama.cpp / OpenAI-compatible /v1/models
	names, oaiErr := c.fetchOpenAIModels(ctx, base+"/v1/models")
	if oaiErr == nil && len(names) > 0 {
		chosen, err := PickBestModel(c.cfg.Model, names)
		if err == nil {
			c.resolvedModel = chosen
			c.useOpenAIAPI = true
			return chosen, nil
		}
	}
	if oaiErr != nil && strings.Contains(oaiErr.Error(), "401") {
		return "", fmt.Errorf("認証エラー (401): config.toml の [ollama].api_key または環境変数 FLAC_TAGGER_API_KEY を設定してください")
	}

	// 2. Fallback to Ollama /api/tags
	endpoint := base + "/api/tags"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		if c.cfg.Model != "" && !strings.EqualFold(c.cfg.Model, "auto") {
			c.useOpenAIAPI = true
			return c.cfg.Model, nil
		}
		return "", fmt.Errorf("LLM model discovery failed (%s): %w", base, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		if c.cfg.Model != "" && !strings.EqualFold(c.cfg.Model, "auto") {
			c.useOpenAIAPI = true
			return c.cfg.Model, nil
		}
		return "", fmt.Errorf("ollama /api/tags HTTP %d", resp.StatusCode)
	}

	var tr tagsResponse
	if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil {
		return "", fmt.Errorf("decode /api/tags: %w", err)
	}

	names = make([]string, 0, len(tr.Models))
	for _, m := range tr.Models {
		if n := strings.TrimSpace(m.Name); n != "" {
			names = append(names, n)
		}
	}
	chosen, err := PickBestModel(c.cfg.Model, names)
	if err != nil {
		return "", err
	}
	c.resolvedModel = chosen
	c.useOpenAIAPI = false
	return chosen, nil
}

func (c *OllamaClient) fetchOpenAIModels(ctx context.Context, endpoint string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if key := strings.TrimSpace(c.cfg.APIKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var mr openAIModelsResponse
	if err := json.NewDecoder(resp.Body).Decode(&mr); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(mr.Data))
	for _, m := range mr.Data {
		if id := strings.TrimSpace(m.ID); id != "" {
			names = append(names, id)
		}
	}
	return names, nil
}

// PickBestModel selects the best model name from Ollama's installed model list.
func PickBestModel(preferred string, available []string) (string, error) {
	if len(available) == 0 {
		return "", fmt.Errorf("no models installed on Ollama server")
	}
	pref := strings.ToLower(strings.TrimSpace(preferred))
	if pref != "" && pref != "auto" {
		for _, m := range available {
			if strings.EqualFold(m, pref) {
				return m, nil
			}
		}
		for _, m := range available {
			if strings.HasPrefix(strings.ToLower(m), pref) {
				return m, nil
			}
		}
		for _, m := range available {
			if strings.Contains(strings.ToLower(m), pref) {
				return m, nil
			}
		}
	}
	// Auto priority: qwen4 > qwen > first available
	for _, needle := range []string{"qwen4", "qwen"} {
		for _, m := range available {
			if strings.Contains(strings.ToLower(m), needle) {
				return m, nil
			}
		}
	}
	return available[0], nil
}

// ResearchAlbum sends album/track metadata plus web-fetched pages to Ollama (Qwen4)
// and returns structured TrackProposals.
func (c *OllamaClient) ResearchAlbum(
	ctx context.Context,
	album model.Album,
	tracks []model.Track,
	pages []search.FetchedPage,
) ([]model.TrackProposal, error) {
	modelName, err := c.ResolveModel(ctx)
	if err != nil {
		return nil, err
	}
	prompt := buildAlbumPrompt(album, tracks, pages)

	messages := []chatMessage{
		{
			Role: "system",
			Content: `You are a meticulous music metadata researcher performing double-source cross-verification.
Given an album's existing track tags and web evidence (which may include MusicBrainz Exact MBID data AND independent sources like Wikipedia / VGMdb), extract accurate credits for each track.
Strict Confidence & Cross-Verification Rules:
1. "high": Credits are corroborated (agreed upon) by BOTH MusicBrainz Exact MBID AND an independent source (Wikipedia/VGMdb/official page). State "ダブル突合一致" in notes.
2. "medium": Credits are supported by only ONE reliable source (either MusicBrainz alone or Wikipedia/VGMdb alone). State which source in notes.
3. "low": Sources CONFLICT with each other, or evidence is missing/ambiguous. Leave uncertain fields empty and explain the conflict or missing info in notes so the user can mark it HOLD.
4. For "date": ALWAYS use the release date of THIS album/edition (NEVER the recording year or an earlier single's year). NEVER downgrade precision from YYYY-MM-DD to YYYY; if the existing YYYY-MM-DD is already valid or you only know the year, leave "date": "" (unchanged).
5. For "comment", only add anime/movie/game/drama tie-in source works if verified.
6. Return ONLY valid RFC 8259 JSON matching the requested schema. NEVER use unescaped double quotes inside JSON string values (use 『』 or single quotes instead).`,
		},
		{
			Role:    "user",
			Content: prompt,
		},
	}

	var content string
	if c.useOpenAIAPI {
		content, err = c.callOpenAIChat(ctx, modelName, messages)
	} else {
		content, err = c.callOllamaChat(ctx, modelName, messages)
	}
	if err != nil {
		return nil, err
	}

	props, parseErr := ParseAlbumProposalJSON(content, tracks, modelName)
	if parseErr != nil {
		// Automatic 1-shot JSON repair retry
		repairMsgs := append(messages,
			chatMessage{Role: "assistant", Content: content},
			chatMessage{
				Role:    "user",
				Content: fmt.Sprintf("Your previous JSON was invalid (%v). Fix the syntax error (escape any double quotes inside strings) and return ONLY valid RFC 8259 JSON.", parseErr),
			},
		)
		var fixed string
		if c.useOpenAIAPI {
			fixed, err = c.callOpenAIChat(ctx, modelName, repairMsgs)
		} else {
			fixed, err = c.callOllamaChat(ctx, modelName, repairMsgs)
		}
		if err == nil {
			if props2, err2 := ParseAlbumProposalJSON(fixed, tracks, modelName); err2 == nil {
				return verifyAndSanitizeProposals(props2, tracks, pages), nil
			}
		}
		return nil, parseErr
	}
	return verifyAndSanitizeProposals(props, tracks, pages), nil
}

// verifyAndSanitizeProposals enforces deterministic Go-side guardrails:
// 1. DATE precision downgrade prevention (YYYY-MM-DD -> YYYY blocked).
// 2. EvidenceURLs restricted strictly to URLs actually fetched in `pages` (prevents hallucinated URLs).
// 3. Confidence capped by actual distinct fetched source hosts (0 -> low, 1 -> medium, >=2 -> high allowed).
func verifyAndSanitizeProposals(props []model.TrackProposal, tracks []model.Track, pages []search.FetchedPage) []model.TrackProposal {
	trackByID := make(map[int64]model.Track, len(tracks))
	for _, tr := range tracks {
		trackByID[tr.ID] = tr
	}

	allowedURLs := make(map[string]bool, len(pages))
	distinctHosts := make(map[string]bool)
	for _, p := range pages {
		u := strings.TrimSpace(p.URL)
		if u == "" {
			continue
		}
		allowedURLs[u] = true
		if parsed, err := url.Parse(u); err == nil && parsed.Host != "" {
			distinctHosts[strings.ToLower(parsed.Host)] = true
		}
	}

	maxConf := model.ConfidenceLow
	if len(distinctHosts) >= 2 {
		maxConf = model.ConfidenceHigh
	} else if len(distinctHosts) == 1 {
		maxConf = model.ConfidenceMedium
	}

	for i := range props {
		if tr, ok := trackByID[props[i].TrackID]; ok {
			props[i].Proposed = diff.SanitizeProposal(tr.Tags, props[i].Proposed)
		}

		// Filter evidence URLs against actually fetched pages
		verifiedURLs := make([]string, 0, len(props[i].EvidenceURLs))
		for _, u := range props[i].EvidenceURLs {
			u = strings.TrimSpace(u)
			if allowedURLs[u] {
				verifiedURLs = append(verifiedURLs, u)
			}
		}
		props[i].EvidenceURLs = verifiedURLs

		// Cap confidence by actual source count
		props[i].Confidence = capConfidence(props[i].Confidence, maxConf)
	}
	return props
}

func capConfidence(actual, limit model.Confidence) model.Confidence {
	rank := func(c model.Confidence) int {
		switch c {
		case model.ConfidenceHigh:
			return 3
		case model.ConfidenceMedium:
			return 2
		default:
			return 1
		}
	}
	if rank(actual) > rank(limit) {
		return limit
	}
	return actual
}

func (c *OllamaClient) callOpenAIChat(ctx context.Context, modelName string, messages []chatMessage) (string, error) {
	content, statusCode, err := c.doOpenAIChat(ctx, modelName, messages, true)
	if err != nil && (statusCode == http.StatusBadGateway || statusCode == http.StatusBadRequest) {
		// Retry once without strict response_format if server proxy rejected structured output
		content2, _, err2 := c.doOpenAIChat(ctx, modelName, messages, false)
		if err2 == nil {
			return content2, nil
		}
	}
	return content, err
}

func (c *OllamaClient) doOpenAIChat(ctx context.Context, modelName string, messages []chatMessage, useJSONFormat bool) (string, int, error) {
	reqBody := openAIChatRequest{
		Model:    modelName,
		Messages: messages,
	}
	if useJSONFormat {
		reqBody.ResponseFormat = &struct {
			Type string `json:"type"`
		}{Type: "json_object"}
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return "", 0, err
	}

	endpoint := strings.TrimRight(c.cfg.BaseURL, "/") + "/v1/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if key := strings.TrimSpace(c.cfg.APIKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("llama.cpp /v1/chat/completions failed (%s): %w", endpoint, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", resp.StatusCode, fmt.Errorf("llama.cpp HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var oaiResp openAIChatResponse
	if err := json.NewDecoder(resp.Body).Decode(&oaiResp); err != nil {
		return "", resp.StatusCode, fmt.Errorf("decode /v1/chat/completions response: %w", err)
	}
	if len(oaiResp.Choices) == 0 {
		return "", resp.StatusCode, fmt.Errorf("llama.cpp returned empty choices")
	}
	return oaiResp.Choices[0].Message.Content, resp.StatusCode, nil
}

func (c *OllamaClient) callOllamaChat(ctx context.Context, modelName string, messages []chatMessage) (string, error) {
	reqBody := chatRequest{
		Model:    modelName,
		Messages: messages,
		Stream:   false,
		Format:   "json",
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return "", err
	}

	endpoint := strings.TrimRight(c.cfg.BaseURL, "/") + "/api/chat"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if key := strings.TrimSpace(c.cfg.APIKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("ollama request failed (%s): %w", endpoint, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("ollama HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var chatResp chatResponse
	if err := json.NewDecoder(resp.Body).Decode(&chatResp); err != nil {
		return "", fmt.Errorf("decode ollama response: %w", err)
	}
	return chatResp.Message.Content, nil
}

// ParseAlbumProposalJSON parses the structured JSON returned by Ollama into TrackProposals.
func ParseAlbumProposalJSON(rawJSON string, tracks []model.Track, modelName string) ([]model.TrackProposal, error) {
	rawJSON = strings.TrimSpace(rawJSON)
	// Strip markdown fences or surrounding prose by extracting outermost { ... }
	if start := strings.IndexByte(rawJSON, '{'); start >= 0 {
		if end := strings.LastIndexByte(rawJSON, '}'); end > start {
			rawJSON = rawJSON[start : end+1]
		}
	}

	var parsed llmAlbumResponse
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		return nil, fmt.Errorf("parse llm json: %w", err)
	}

	trackByNum := make(map[int]model.Track, len(tracks))
	for _, t := range tracks {
		trackByNum[t.TrackNumber] = t
	}

	out := make([]model.TrackProposal, 0, len(parsed.Tracks))
	for _, item := range parsed.Tracks {
		tr, ok := trackByNum[item.TrackNumber]
		if !ok {
			continue
		}
		tags := make(model.TagSet)
		tags.Set("COMPOSER", item.Composer)
		tags.Set("ARRANGER", item.Arranger)
		tags.Set("LYRICIST", item.Lyricist)
		tags.Set("PERFORMER", item.Performer)
		tags.Set("REMIXER", item.Remixer)
		if strings.TrimSpace(item.Date) != "" {
			tags.Set("DATE", []string{item.Date})
		}
		tags.Set("COMMENT", item.Comment)

		conf := model.ConfidenceLow
		switch strings.ToLower(strings.TrimSpace(item.Confidence)) {
		case "high":
			conf = model.ConfidenceHigh
		case "medium":
			conf = model.ConfidenceMedium
		}

		out = append(out, model.TrackProposal{
			TrackID:      tr.ID,
			TrackNumber:  tr.TrackNumber,
			CandidateIdx: 1,
			Proposed:     tags,
			Confidence:   conf,
			EvidenceURLs: item.EvidenceURLs,
			Notes:        strings.TrimSpace(item.Notes),
			ModelName:    modelName,
			CreatedAt:    time.Now().UTC(),
		})
	}
	return out, nil
}

func buildAlbumPrompt(album model.Album, tracks []model.Track, pages []search.FetchedPage) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Album\nArtist: %s\nTitle: %s\nDate: %s\n\n# Existing Tracks\n", album.Artist, album.Title, album.Date)
	for _, t := range tracks {
		fmt.Fprintf(&b, "- Track %02d: %s | COMPOSER=%s | ARRANGER=%s | LYRICIST=%s | PERFORMER=%s | REMIXER=%s | DATE=%s\n",
			t.TrackNumber,
			t.Title,
			t.Tags.Joined("COMPOSER"),
			t.Tags.Joined("ARRANGER"),
			t.Tags.Joined("LYRICIST"),
			t.Tags.Joined("PERFORMER"),
			t.Tags.Joined("REMIXER"),
			t.Tags.Joined("DATE"),
		)
	}

	b.WriteString("\n# Web Evidence\n")
	if len(pages) == 0 {
		b.WriteString("(No web pages fetched)\n")
	} else {
		for i, p := range pages {
			fmt.Fprintf(&b, "## Source %d: %s\nURL: %s\nSnippet: %s\n", i+1, p.Title, p.URL, p.Snippet)
			if p.Text != "" {
				fmt.Fprintf(&b, "Content:\n%s\n\n", p.Text)
			}
		}
	}

	b.WriteString(`
# Output JSON Schema
Return JSON with this exact structure:
{
  "tracks": [
    {
      "track_number": 1,
      "composer": ["Name 1", "Name 2"],
      "arranger": ["Name 1"],
      "lyricist": ["Name 1"],
      "performer": ["Name 1"],
      "remixer": [],
      "date": "YYYY-MM-DD or YYYY",
      "comment": ["TVアニメ『作品名』OPテーマ (出典アニメ・映画・ゲーム等がある場合のみ)"],
      "confidence": "high | medium | low",
      "evidence_urls": ["https://..."],
      "notes": "Brief note in Japanese"
    }
  ]
}
`)
	return b.String()
}
