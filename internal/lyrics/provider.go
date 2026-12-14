package lyrics

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Candidate struct {
	Source    string // "LRCLIB", "NetEase", "QQMusic", "Genius"
	Title     string
	Artist    string
	SyncedLRC string
	PlainText string
	URL       string
}

func (c Candidate) BestText() string {
	if strings.TrimSpace(c.SyncedLRC) != "" {
		return strings.TrimSpace(c.SyncedLRC)
	}
	return strings.TrimSpace(c.PlainText)
}

type Client struct {
	httpClient *http.Client
	userAgent  string
}

func NewClient(timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 12 * time.Second
	}
	return &Client{
		httpClient: &http.Client{Timeout: timeout},
		userAgent:  "flac-tagger/0.1 (+https://github.com/letwir/flac_tagger)",
	}
}

// FetchAll queries LRCLIB, NetEase, QQ Music, and Genius in order and aggregates found candidates.
func (c *Client) FetchAll(ctx context.Context, artist, title, album string) []Candidate {
	var all []Candidate

	if res, err := c.SearchLRCLIB(ctx, artist, title, album); err == nil {
		all = append(all, res...)
	}
	if res, err := c.SearchNetEase(ctx, artist, title); err == nil {
		all = append(all, res...)
	}
	if res, err := c.SearchQQMusic(ctx, artist, title); err == nil {
		all = append(all, res...)
	}
	if res, err := c.SearchGenius(ctx, artist, title); err == nil {
		all = append(all, res...)
	}

	return all
}

// SearchLRCLIB queries https://lrclib.net/api/search (free, structured JSON with synced & plain lyrics).
func (c *Client) SearchLRCLIB(ctx context.Context, artist, title, album string) ([]Candidate, error) {
	q := url.Values{}
	if strings.TrimSpace(title) != "" {
		q.Set("track_name", title)
	}
	if strings.TrimSpace(artist) != "" {
		q.Set("artist_name", artist)
	}
	if strings.TrimSpace(album) != "" {
		q.Set("album_name", album)
	}
	endpoint := "https://lrclib.net/api/search?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("lrclib HTTP %d", resp.StatusCode)
	}

	var items []struct {
		ID           int    `json:"id"`
		TrackName    string `json:"trackName"`
		ArtistName   string `json:"artistName"`
		PlainLyrics  string `json:"plainLyrics"`
		SyncedLyrics string `json:"syncedLyrics"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&items); err != nil {
		return nil, err
	}

	out := make([]Candidate, 0, min(len(items), 3))
	for i, it := range items {
		if i >= 3 {
			break
		}
		if strings.TrimSpace(it.SyncedLyrics) == "" && strings.TrimSpace(it.PlainLyrics) == "" {
			continue
		}
		out = append(out, Candidate{
			Source:    "LRCLIB",
			Title:     it.TrackName,
			Artist:    it.ArtistName,
			SyncedLRC: it.SyncedLyrics,
			PlainText: it.PlainLyrics,
			URL:       fmt.Sprintf("https://lrclib.net/api/get/%d", it.ID),
		})
	}
	return out, nil
}

// SearchNetEase queries NetEase Cloud Music public search + lyric endpoints.
func (c *Client) SearchNetEase(ctx context.Context, artist, title string) ([]Candidate, error) {
	q := url.Values{}
	q.Set("s", strings.TrimSpace(artist+" "+title))
	q.Set("type", "1")
	q.Set("limit", "2")
	endpoint := "https://music.163.com/api/search/get/web?" + q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Referer", "https://music.163.com/")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("netease search HTTP %d", resp.StatusCode)
	}

	var searchResp struct {
		Result struct {
			Songs []struct {
				ID      int64  `json:"id"`
				Name    string `json:"name"`
				Artists []struct {
					Name string `json:"name"`
				} `json:"artists"`
			} `json:"songs"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&searchResp); err != nil {
		return nil, err
	}

	var out []Candidate
	for _, song := range searchResp.Result.Songs {
		lrc, err := c.fetchNetEaseLyric(ctx, song.ID)
		if err != nil || strings.TrimSpace(lrc) == "" {
			continue
		}
		art := ""
		if len(song.Artists) > 0 {
			art = song.Artists[0].Name
		}
		out = append(out, Candidate{
			Source:    "NetEase",
			Title:     song.Name,
			Artist:    art,
			SyncedLRC: lrc,
			URL:       fmt.Sprintf("https://music.163.com/#/song?id=%d", song.ID),
		})
	}
	return out, nil
}

func (c *Client) fetchNetEaseLyric(ctx context.Context, songID int64) (string, error) {
	endpoint := fmt.Sprintf("https://music.163.com/api/song/lyric?id=%d&lv=1&kv=1&tv=-1", songID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Referer", "https://music.163.com/")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var lrcResp struct {
		Lrc struct {
			Lyric string `json:"lyric"`
		} `json:"lrc"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&lrcResp); err != nil {
		return "", err
	}
	return lrcResp.Lrc.Lyric, nil
}

// SearchQQMusic queries QQ Music search endpoint and returns matched song metadata/links.
func (c *Client) SearchQQMusic(ctx context.Context, artist, title string) ([]Candidate, error) {
	q := url.Values{}
	q.Set("w", strings.TrimSpace(artist+" "+title))
	q.Set("format", "json")
	q.Set("n", "2")
	endpoint := "https://c.y.qq.com/soso/fcgi-bin/client_search_cp?" + q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Referer", "https://y.qq.com/")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("qqmusic HTTP %d", resp.StatusCode)
	}

	var qqResp struct {
		Data struct {
			Song struct {
				List []struct {
					SongMid  string `json:"songmid"`
					SongName string `json:"songname"`
					Singer   []struct {
						Name string `json:"name"`
					} `json:"singer"`
				} `json:"list"`
			} `json:"song"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&qqResp); err != nil {
		return nil, err
	}

	var out []Candidate
	for _, s := range qqResp.Data.Song.List {
		art := ""
		if len(s.Singer) > 0 {
			art = s.Singer[0].Name
		}
		out = append(out, Candidate{
			Source: "QQMusic",
			Title:  s.SongName,
			Artist: art,
			URL:    fmt.Sprintf("https://y.qq.com/n/ryqq/songDetail/%s", s.SongMid),
		})
	}
	return out, nil
}

// SearchGenius queries Genius public search API for song URLs.
func (c *Client) SearchGenius(ctx context.Context, artist, title string) ([]Candidate, error) {
	q := url.Values{}
	q.Set("q", strings.TrimSpace(artist+" "+title))
	endpoint := "https://genius.com/api/search/multi?" + q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("genius HTTP %d", resp.StatusCode)
	}

	var gResp struct {
		Response struct {
			Sections []struct {
				Type string `json:"type"`
				Hits []struct {
					Result struct {
						Title       string `json:"title"`
						ArtistNames string `json:"artist_names"`
						URL         string `json:"url"`
					} `json:"result"`
				} `json:"hits"`
			} `json:"sections"`
		} `json:"response"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&gResp); err != nil {
		return nil, err
	}

	var out []Candidate
	for _, sec := range gResp.Response.Sections {
		if sec.Type != "song" {
			continue
		}
		for i, h := range sec.Hits {
			if i >= 2 {
				break
			}
			out = append(out, Candidate{
				Source: "Genius",
				Title:  h.Result.Title,
				Artist: h.Result.ArtistNames,
				URL:    h.Result.URL,
			})
		}
	}
	return out, nil
}
