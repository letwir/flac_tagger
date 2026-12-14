package search

import (
	"strings"
	"testing"
)

func TestParseDuckDuckGoHTML(t *testing.T) {
	htmlDoc := `
<html><body>
  <div class="result">
    <a class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.com%2Fdiscography">Official Discography</a>
    <a class="result__snippet">Composer: Taro Yamada, Arranger: Hanako Sato</a>
  </div>
</body></html>`

	res, err := ParseDuckDuckGoHTML(strings.NewReader(htmlDoc), 5)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res) != 1 {
		t.Fatalf("expected 1 result, got %d", len(res))
	}
	if res[0].URL != "https://example.com/discography" {
		t.Errorf("unexpected unwrapped URL: %q", res[0].URL)
	}
	if !strings.Contains(res[0].Snippet, "Taro Yamada") {
		t.Errorf("unexpected snippet: %q", res[0].Snippet)
	}
}

func TestExtractCleanText(t *testing.T) {
	raw := `<html><head><style>body{color:red}</style><script>alert(1)</script></head>
<body><nav>Menu</nav><main><h1>Album Credits</h1><p>作曲：山田太郎 / 編曲：佐藤花子</p></main><footer>Copyright</footer></body></html>`

	text, err := ExtractCleanText(strings.NewReader(raw), 500)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(text, "alert(1)") || strings.Contains(text, "Menu") || strings.Contains(text, "Copyright") {
		t.Errorf("boilerplate not stripped: %q", text)
	}
	if !strings.Contains(text, "山田太郎") || !strings.Contains(text, "佐藤花子") {
		t.Errorf("expected credits in extracted text: %q", text)
	}
}
