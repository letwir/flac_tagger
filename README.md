# flac_tagger

[日本語](#日本語) | [English](#english) | [LLM Reference (POLYGLYPH)](README-forLLM.md)

---

## 日本語

### ナニコレ？
ローカルの FLAC 音楽ライブラリ（**埋め込み `CUESHEET` 形式**・**1曲1ファイル形式**の両対応）から既存タグを抽出し、**MusicBrainz（MBID完全一致）・Wikipedia・VGMdb** と **ローカル LLM（`llama.cpp` / Ollama）** のダブル突合で **作曲者・編曲者・作詞者・演奏者・リミキサー・発売日・出典作品（`COMMENT`）** を検証し、TUI 上で眺めながら承認・却下・保留（`HOLD` タグ埋め込み）・安全な書き戻し（Undo 対応）ができる Go 製ツールです。

### 概要
- **埋め込み `CUESHEET` & 1曲1ファイル FLAC 両対応**:
  - 埋め込み `CUESHEET` は `INDEX`/`FILE`/`FLAGS` を無損失で保持し、トラック単位の `PERFORMER` や `REM COMPOSER` / `REM ARRANGER` / `REM LYRICIST` / `REM REMIXER` / `REM DATE` / `REM COMMENT` / `REM TAGGER_STATUS` を更新。
  - 1曲1ファイル FLAC はマルチバリュー Vorbis Comment（foobar2000 で `; ` 表示）を優先。
- **2TB・数万曲規模対応**: `mtime` + `size` による SQLite 差分スキャン、通常モード（未判定のみ）/全表示モード切替、ジャンル別絞り込み、`PageUp`/`PageDown` 高速移動。
- **ダブル突合による確度推定**: `MUSICBRAINZ_ALBUMID` がある場合は MusicBrainz 公式 API と Wikipedia/VGMdb の双方を突合し、`high` / `medium` / `low` を判定。
- **別画面「歌詞モード」（`L` キー）**: LRCLIB / NetEase Cloud Music / QQ Music / Genius から歌詞候補を横断検索。
- **安全な書き戻し & Undo**: 書き換え前に元タグと `CUESHEET` 全文を SQLite にバックアップし、`u` または `undo` で即座に復元可能。

### 使い方
```powershell
# 1. 設定ファイルを作成（llama.cpp / Ollama の URL や API キーを設定）
Copy-Item config.example.toml config.toml

# 2. ビルド
go build -o flac-tagger.exe ./cmd/flac-tagger

# 3. 差分スキャン（読み取り専用）
.\flac-tagger.exe scan "M:\Music\album" --limit 20

# 4. TUI 起動
.\flac-tagger.exe tui

# 5. 直前の書込を Undo
.\flac-tagger.exe undo
```

#### 主なキーバインド
- `Enter`: アルバムを開く / 提案を承認
- `1`〜`9`: 候補番号でダイレクト選択
- `Esc`: 拒否（現状維持） / 絞込解除
- `?` / `/`: 保留（`TAGGER_STATUS=HOLD` カスタムタグを予約）
- `f`: Web検索 + LLM 調査（歌詞モード時は歌詞検索）
- `L`: クレジット画面 ⇄ 歌詞モード切替
- `g`: ジャンル別絞り込み / `m`: 通常（未判定のみ）⇄ 全表示切替
- `PageUp` / `PageDown`: 高速スクロール
- `w`: 承認＆保留を FLAC へ書き戻し（確認プロンプト付き） / `u`: Undo

### Docs
- [README-forLLM.md](README-forLLM.md) — LLM / エージェント向け POLYGLYPH 圧縮仕様書
- [config.example.toml](config.example.toml) — 設定ファイルテンプレート

---

## English

### What is this?
A Go-based interactive TUI tool for auditing and updating **FLAC** music tags (supporting both **embedded `CUESHEET`** single-file albums and **1-track-1-file** FLACs). It cross-verifies credits (`COMPOSER`, `ARRANGER`, `LYRICIST`, `PERFORMER`, `REMIXER`, `DATE`, and tie-in source works in `COMMENT`) using **MusicBrainz (exact Release MBID)**, **Wikipedia (ja/en)**, **VGMdb**, and a local **OpenAI-compatible (`llama.cpp`) / Ollama** LLM, with safe SQLite-backed Undo.

### Overview
- **Lossless Embedded `CUESHEET` & Multi-value Vorbis Comments**: Preserves all `INDEX`/`FILE`/`FLAGS` lines in embedded CUE sheets and writes multi-value Vorbis Comments (foobar2000 `; ` compatible) for split FLACs.
- **Built for 2TB+ Libraries**: Incremental SQLite scanning (`mtime` + `size`), Normal (pending-only) vs All view toggle, Genre drill-down, and `PageUp`/`PageDown` navigation.
- **Double-Source Cross-Verification**: Corroborates MusicBrainz Release MBID data against independent Wikipedia/VGMdb sources to assign `high` / `medium` / `low` confidence, while preventing `YYYY-MM-DD` → `YYYY` release-date downgrades.
- **Dedicated Lyrics Mode (`L`)**: Searches LRCLIB, NetEase Cloud Music, QQ Music, and Genius in order.
- **Safe Apply & Undo**: Snapshots original Vorbis Comments and full `CUESHEET` text into SQLite before modifying any file.

### Usage
```bash
cp config.example.toml config.toml
go build -o flac-tagger ./cmd/flac-tagger
./flac-tagger scan "/path/to/music" --limit 20
./flac-tagger tui
```

### Docs
- [README-forLLM.md](README-forLLM.md) — Compact POLYGLYPH specification for LLMs & coding agents
- [config.example.toml](config.example.toml) — Configuration template
