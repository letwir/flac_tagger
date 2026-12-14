package search

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/letwir/flac_tagger/internal/config"
	"golang.org/x/net/html"
)

type SearchResult struct {
	Title   string
	URL     string
	Snippet string
}

type FetchedPage struct {
	Title   string
	URL     string
	Snippet string
	Text    string
}

type Client struct {
	httpClient *http.Client
	cfg        config.SearchConfig
}

func NewClient(cfg config.SearchConfig) *Client {
	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &Client{
		httpClient: &http.Client{Timeout: timeout},
		cfg:        cfg,
	}
}

// SearchAndFetch gathers clean web evidence from reliable free APIs (MusicBrainz by exact MBID if present,
// Japanese & English Wikipedia, VGMdb) plus optional DuckDuckGo fallback.
func (c *Client) SearchAndFetch(ctx context.Context, query string) ([]FetchedPage, error) {
	return c.SearchAndFetchWithMBID(ctx, query, "")
}

func (c *Client) SearchAndFetchWithMBID(ctx context.Context, query, releaseMBID string) ([]FetchedPage, error) {
	if !c.cfg.Enabled {
		return nil, nil
	}
	maxChars := c.cfg.PageMaxChars
	if maxChars <= 0 {
		maxChars = 6000
	}

	var pages []FetchedPage

	// 0. Exact MusicBrainz Release lookup if MUSICBRAINZ_ALBUMID is present in tags
	if mbid := strings.TrimSpace(releaseMBID); mbid != "" {
		if mbPage, err := c.FetchMusicBrainzRelease(ctx, mbid, maxChars); err == nil && mbPage != nil {
			pages = append(pages, *mbPage)
		}
	}

	// 1. Japanese Wikipedia API (full clean article text including tracklists & credits)
	if wpPages, err := c.SearchWikipedia(ctx, "ja", query, 2, maxChars); err == nil {
		pages = append(pages, wpPages...)
	}

	// 2. English Wikipedia API (if fewer than 2 pages found)
	if len(pages) < 2 {
		if wpPages, err := c.SearchWikipedia(ctx, "en", query, 1, maxChars); err == nil {
			pages = append(pages, wpPages...)
		}
	}

	// 3. VGMdb JSON API (strong for anime/game/doujin composer/arranger credits)
	if vgPages, err := c.SearchVGMdb(ctx, query, maxChars); err == nil {
		pages = append(pages, vgPages...)
	}

	// 4. Fallback to DuckDuckGo HTML if still empty
	if len(pages) == 0 {
		if results, err := c.SearchDuckDuckGo(ctx, query); err == nil {
			maxFetch := c.cfg.MaxPagesToFetch
			if maxFetch <= 0 {
				maxFetch = 3
			}
			fetched := 0
			for _, r := range results {
				p := FetchedPage{Title: r.Title, URL: r.URL, Snippet: r.Snippet}
				if fetched < maxFetch && r.URL != "" {
					if bodyText, err := c.FetchCleanText(ctx, r.URL, maxChars); err == nil && bodyText != "" {
						p.Text = bodyText
						fetched++
					}
				}
				pages = append(pages, p)
			}
		}
	}

	return pages, nil
}

// FetchMusicBrainzRelease fetches exact release + track + work credits from MusicBrainz WS v2 by Release MBID.
func (c *Client) FetchMusicBrainzRelease(ctx context.Context, releaseMBID string, maxChars int) (*FetchedPage, error) {
	endpoint := fmt.Sprintf(
		"https://musicbrainz.org/ws/2/release/%s?inc=recordings+artist-credits+artist-rels+work-rels+work-level-rels&fmt=json",
		url.PathEscape(releaseMBID),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("musicbrainz HTTP %d", resp.StatusCode)
	}

	var rel struct {
		Title string `json:"title"`
		Date  string `json:"date"`
		Media []struct {
			Tracks []struct {
				Number    string `json:"number"`
				Title     string `json:"title"`
				Recording struct {
					Relations []struct {
						Type   string `json:"type"`
						Artist *struct {
							Name string `json:"name"`
						} `json:"artist"`
						Work *struct {
							Relations []struct {
								Type   string `json:"type"`
								Artist *struct {
									Name string `json:"name"`
								} `json:"artist"`
							} `json:"relations"`
						} `json:"work"`
					} `json:"relations"`
				} `json:"recording"`
			} `json:"tracks"`
		} `json:"media"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return nil, err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "MusicBrainz Release: %s (Date: %s, MBID: %s)\n", rel.Title, rel.Date, releaseMBID)
	for _, med := range rel.Media {
		for _, tr := range med.Tracks {
			var rels []string
			for _, r := range tr.Recording.Relations {
				if r.Artist != nil && r.Artist.Name != "" {
					rels = append(rels, fmt.Sprintf("%s=%s", r.Type, r.Artist.Name))
				}
				if r.Work != nil {
					for _, wr := range r.Work.Relations {
						if wr.Artist != nil && wr.Artist.Name != "" {
							rels = append(rels, fmt.Sprintf("%s=%s", wr.Type, wr.Artist.Name))
						}
					}
				}
			}
			fmt.Fprintf(&b, "- Track %s: %s | %s\n", tr.Number, tr.Title, strings.Join(rels, ", "))
		}
	}

	text := strings.TrimSpace(b.String())
	if maxChars > 0 {
		runes := []rune(text)
		if len(runes) > maxChars {
			text = string(runes[:maxChars]) + "..."
		}
	}
	return &FetchedPage{
		Title: rel.Title + " (MusicBrainz Exact MBID)",
		URL:   "https://musicbrainz.org/release/" + releaseMBID,
		Text:  text,
	}, nil
}

// SearchWikipedia queries Wikipedia's official MediaWiki API and fetches clean plain-text extracts.
func (c *Client) SearchWikipedia(ctx context.Context, lang, query string, limit, maxChars int) ([]FetchedPage, error) {
	if limit <= 0 {
		limit = 2
	}
	q := url.Values{}
	q.Set("action", "query")
	q.Set("list", "search")
	q.Set("srsearch", query)
	q.Set("srlimit", fmt.Sprintf("%d", limit))
	q.Set("format", "json")

	endpoint := fmt.Sprintf("https://%s.wikipedia.org/w/api.php?%s", lang, q.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("wikipedia HTTP %d", resp.StatusCode)
	}

	var sr struct {
		Query struct {
			Search []struct {
				PageID int    `json:"pageid"`
				Title  string `json:"title"`
			} `json:"search"`
		} `json:"query"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&sr); err != nil {
		return nil, err
	}

	var pages []FetchedPage
	for _, item := range sr.Query.Search {
		text, err := c.fetchWikipediaExtract(ctx, lang, item.PageID, maxChars)
		if err != nil || strings.TrimSpace(text) == "" {
			continue
		}
		pages = append(pages, FetchedPage{
			Title: item.Title + " (Wikipedia)",
			URL:   fmt.Sprintf("https://%s.wikipedia.org/wiki/%s", lang, url.PathEscape(strings.ReplaceAll(item.Title, " ", "_"))),
			Text:  text,
		})
	}
	return pages, nil
}

func (c *Client) fetchWikipediaExtract(ctx context.Context, lang string, pageID, maxChars int) (string, error) {
	q := url.Values{}
	q.Set("action", "query")
	q.Set("prop", "extracts")
	q.Set("explaintext", "1")
	q.Set("pageids", fmt.Sprintf("%d", pageID))
	q.Set("format", "json")

	endpoint := fmt.Sprintf("https://%s.wikipedia.org/w/api.php?%s", lang, q.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", c.userAgent())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var ex struct {
		Query struct {
			Pages map[string]struct {
				Extract string `json:"extract"`
			} `json:"pages"`
		} `json:"query"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&ex); err != nil {
		return "", err
	}
	for _, p := range ex.Query.Pages {
		text := strings.TrimSpace(p.Extract)
		if maxChars > 0 {
			runes := []rune(text)
			if len(runes) > maxChars {
				text = string(runes[:maxChars]) + "..."
			}
		}
		return text, nil
	}
	return "", nil
}

// SearchVGMdb queries vgmdb.info's JSON API for album credits.
func (c *Client) SearchVGMdb(ctx context.Context, query string, maxChars int) ([]FetchedPage, error) {
	endpoint := "https://vgmdb.info/search/albums/" + url.PathEscape(query) + "?format=json"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("vgmdb HTTP %d", resp.StatusCode)
	}

	var sr struct {
		Results struct {
			Albums []struct {
				Link   string            `json:"link"`
				Titles map[string]string `json:"titles"`
			} `json:"albums"`
		} `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&sr); err != nil {
		return nil, err
	}
	if len(sr.Results.Albums) == 0 {
		return nil, nil
	}

	top := sr.Results.Albums[0]
	detailURL := "https://vgmdb.info/" + strings.TrimPrefix(top.Link, "/") + "?format=json"
	req2, err := http.NewRequestWithContext(ctx, http.MethodGet, detailURL, nil)
	if err != nil {
		return nil, err
	}
	req2.Header.Set("User-Agent", c.userAgent())
	resp2, err := c.httpClient.Do(req2)
	if err != nil {
		return nil, err
	}
	defer resp2.Body.Close()
	if resp2.StatusCode >= 400 {
		return nil, nil
	}

	rawBytes, err := io.ReadAll(io.LimitReader(resp2.Body, int64(maxChars*3)))
	if err != nil {
		return nil, err
	}
	text := string(rawBytes)
	if maxChars > 0 {
		runes := []rune(text)
		if len(runes) > maxChars {
			text = string(runes[:maxChars]) + "..."
		}
	}
	title := top.Titles["ja"]
	if title == "" {
		title = top.Titles["en"]
	}
	return []FetchedPage{{
		Title: title + " (VGMdb)",
		URL:   "https://vgmdb.net/" + strings.TrimPrefix(top.Link, "/"),
		Text:  text,
	}}, nil
}

// SearchDuckDuckGo queries DuckDuckGo's lightweight HTML endpoint (no API key required).
func (c *Client) SearchDuckDuckGo(ctx context.Context, query string) ([]SearchResult, error) {
	endpoint := "https://html.duckduckgo.com/html/?q=" + url.QueryEscape(query)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("duckduckgo search failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("duckduckgo returned HTTP %d", resp.StatusCode)
	}

	return ParseDuckDuckGoHTML(resp.Body, c.cfg.MaxResults)
}

// ParseDuckDuckGoHTML extracts result titles, URLs, and snippets from DuckDuckGo HTML.
func ParseDuckDuckGoHTML(r io.Reader, maxResults int) ([]SearchResult, error) {
	if maxResults <= 0 {
		maxResults = 5
	}
	doc, err := html.Parse(r)
	if err != nil {
		return nil, err
	}

	var results []SearchResult
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if len(results) >= maxResults {
			return
		}
		if n.Type == html.ElementNode && n.Data == "a" && hasClass(n, "result__a") {
			href := getAttr(n, "href")
			realURL := unwrapDuckDuckGoURL(href)
			title := strings.TrimSpace(extractNodeText(n))
			if realURL != "" && title != "" {
				results = append(results, SearchResult{
					Title: title,
					URL:   realURL,
				})
			}
		}
		if n.Type == html.ElementNode && (n.Data == "a" || n.Data == "div") && hasClass(n, "result__snippet") {
			if len(results) > 0 && results[len(results)-1].Snippet == "" {
				results[len(results)-1].Snippet = strings.TrimSpace(extractNodeText(n))
			}
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	walk(doc)
	return results, nil
}

// FetchCleanText downloads a web page and strips scripts, styles, navs, and boilerplate.
func (c *Client) FetchCleanText(ctx context.Context, targetURL string, maxChars int) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", c.userAgent())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	// Limit raw download to 2MB
	limited := io.LimitReader(resp.Body, 2*1024*1024)
	return ExtractCleanText(limited, maxChars)
}

var multiSpaceRe = regexp.MustCompile(`[ \t]+`)
var multiNewlineRe = regexp.MustCompile(`\n{3,}`)

// ExtractCleanText parses HTML and returns readable text truncated to maxChars runes.
func ExtractCleanText(r io.Reader, maxChars int) (string, error) {
	doc, err := html.Parse(r)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "script", "style", "noscript", "svg", "nav", "footer", "header", "aside":
				return
			case "p", "div", "li", "tr", "br", "h1", "h2", "h3", "h4", "h5", "h6", "dt", "dd":
				b.WriteByte('\n')
			}
		}
		if n.Type == html.TextNode {
			text := strings.TrimSpace(n.Data)
			if text != "" {
				b.WriteString(text)
				b.WriteByte(' ')
			}
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	walk(doc)

	cleaned := multiSpaceRe.ReplaceAllString(b.String(), " ")
	cleaned = multiNewlineRe.ReplaceAllString(cleaned, "\n\n")
	cleaned = strings.TrimSpace(cleaned)

	if maxChars > 0 {
		runes := []rune(cleaned)
		if len(runes) > maxChars {
			cleaned = string(runes[:maxChars]) + "..."
		}
	}
	return cleaned, nil
}

func (c *Client) userAgent() string {
	if strings.TrimSpace(c.cfg.UserAgent) != "" {
		return c.cfg.UserAgent
	}
	return "flac-tagger/0.1"
}

func unwrapDuckDuckGoURL(raw string) string {
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	if uddg := u.Query().Get("uddg"); uddg != "" {
		return uddg
	}
	return raw
}

func hasClass(n *html.Node, class string) bool {
	for _, a := range n.Attr {
		if a.Key == "class" {
			for _, c := range strings.Fields(a.Val) {
				if c == class {
					return true
				}
			}
		}
	}
	return false
}

func getAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func extractNodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			b.WriteString(cur.Data)
		}
		for ch := cur.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	walk(n)
	return b.String()
}
