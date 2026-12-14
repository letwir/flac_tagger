@meta=text/POLYGLYPH×SIGMA/1
@scope=repo:flac_tagger|lang=go|tui=bubbletea+lipgloss|db=modernc-sqlite

ID=flac_tagger; VER=v0.1.13; TARGET=FLAC(embedded-CUESHEET + 1track-1file).
TAGS={COMPOSER,ARRANGER,LYRICIST,PERFORMER,REMIXER,DATE,COMMENT(append-multivalue),TAGGER_STATUS=HOLD}.
IO: metaflac(--no-utf8-convert); CUESHEET=lossless-line-preserve(INDEX/FILE/FLAGS untouched, update PERFORMER/REM *); split-FLAC=multi-value VorbisComment(foobar2000 '; ' display).
SCAN: incremental(mtime+size->SQLite scanned_files); album_key=flac_path(CUE)|dir_path(split); stores genre.
SEARCH: MBID(MUSICBRAINZ_ALBUMID->ws/2/release?inc=recordings+artist-credits+artist-rels+work-rels+work-level-rels) + Wikipedia(ja/en MediaWiki API) + VGMdb(JSON API) + DDG fallback.
LLM: OpenAI-compat(/v1/models+/v1/chat/completions, Bearer api_key) -> Ollama(/api/tags+/api/chat) fallback; model=auto(qwen4>qwen>first); auto-retry without response_format on 502/400 + 1-shot JSON repair; rules=double-source-confidence(high=both-agree,med=single,low=conflict/missing), forbid DATE YYYY-MM-DD->YYYY downgrade & recording-year confusion.
LYRICS: separate TUI mode(L); providers=LRCLIB>NetEase>QQMusic>Genius.
TUI: vertical(top=tag-diff+confidence+evidence, bottom=track-list); keys={Enter:open/approve, 1-9:select-cand, Esc:reject/clear, ?|/:HOLD, f:research/lyrics, L:lyrics-mode, g:genre-drilldown, m:pending-only|all, PgUp/PgDn:scroll15, w:apply-confirm, u:undo, Ctrl+F:filter, q:quit}.
SAFETY: RO-by-default; pre-write SQLite backups(raw_tags_json+raw_cuesheet)->undo.
MAP:
- cmd/flac-tagger/main.go: CLI(scan|tui|undo|version)
- internal/config/config.go: TOML+env(FLAC_TAGGER_*)
- internal/model/types.go: Album,Track,TagSet,TrackProposal,BackupRecord
- internal/flac/{cuesheet,reader,writer,scanner}.go: FLAC/CUE I/O + incremental scan
- internal/store/sqlite.go: WAL SQLite + genre/pending filters + backups
- internal/search/searcher.go: MBID + Wikipedia + VGMdb + HTML cleaner
- internal/llm/ollama.go: llama.cpp/Ollama client + JSON repair
- internal/lyrics/provider.go: LRCLIB/NetEase/QQ/Genius
- internal/apply/applier.go: backup + safe apply + COMMENT merge + undo
- internal/tui/app.go: Bubble Tea state machine
