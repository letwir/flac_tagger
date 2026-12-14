package tui

import (
	"context"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/letwir/flac_tagger/internal/apply"
	"github.com/letwir/flac_tagger/internal/config"
	"github.com/letwir/flac_tagger/internal/diff"
	"github.com/letwir/flac_tagger/internal/llm"
	"github.com/letwir/flac_tagger/internal/lyrics"
	"github.com/letwir/flac_tagger/internal/model"
	"github.com/letwir/flac_tagger/internal/search"
	"github.com/letwir/flac_tagger/internal/store"
)

type viewMode int

const (
	modeAlbums viewMode = iota
	modeGenres
	modeTracks
	modeLyrics
	modeFilter
	modeConfirmApply
)

type lyricsDoneMsg struct {
	trackID    int64
	candidates []lyrics.Candidate
}

type researchDoneMsg struct {
	albumID   int64
	count     int
	pageCount int
	err       error
}

type applyDoneMsg struct {
	res apply.ApplyResult
	err error
}

type undoDoneMsg struct {
	restored int
	err      error
}

type AppModel struct {
	cfg      config.Config
	store    *store.Store
	searcher *search.Client
	ollama   *llm.OllamaClient
	lyrics   *lyrics.Client

	mode          viewMode
	albums        []model.Album
	albumCursor   int
	genres        []store.GenreCount
	genreCursor   int
	activeGenre   string
	showAll       bool // false = 通常モード(未判定のみ), true = 全表示モード
	tracks        []model.Track
	trackCursor   int
	proposals     map[int64][]model.TrackProposal
	selectedCand  map[int64]int
	lyricCands    map[int64][]lyrics.Candidate
	lyricSelected map[int64]int
	filterText    string
	statusMsg     string
	busy          bool
	width, height int
}

var (
	titleStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("86"))
	selectedStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("229")).Background(lipgloss.Color("57"))
	diffAddStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("82"))
	diffOldStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	holdStyle     = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("214"))
	helpStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("241"))
	paneStyle     = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)
)

func NewAppModel(cfg config.Config, st *store.Store) *AppModel {
	m := &AppModel{
		cfg:          cfg,
		store:        st,
		searcher:      search.NewClient(cfg.Search),
		ollama:        llm.NewOllamaClient(cfg.Ollama),
		lyrics:        lyrics.NewClient(0),
		mode:          modeAlbums,
		proposals:     make(map[int64][]model.TrackProposal),
		selectedCand:  make(map[int64]int),
		lyricCands:    make(map[int64][]lyrics.Candidate),
		lyricSelected: make(map[int64]int),
		statusMsg:     "Enter:選択/承認 | PgUp/PgDn:高速移動 | g:ジャンル絞込 | m:通常/全表示切替 | L:歌詞 | f:調査 | w:書込 | q:終了",
	}
	m.reloadAlbums()
	return m
}

func (m *AppModel) reloadAlbums() {
	albums, err := m.store.ListAlbumsFiltered(m.filterText, m.activeGenre, !m.showAll, 2000)
	if err != nil {
		m.statusMsg = fmt.Sprintf("アルバム読込エラー: %v", err)
		return
	}
	m.albums = albums
	if m.albumCursor >= len(m.albums) {
		m.albumCursor = max(0, len(m.albums)-1)
	}
}

func (m *AppModel) reloadGenres() {
	genres, err := m.store.ListGenres(!m.showAll)
	if err != nil {
		m.statusMsg = fmt.Sprintf("ジャンル読込エラー: %v", err)
		return
	}
	m.genres = genres
	if m.genreCursor >= len(m.genres) {
		m.genreCursor = max(0, len(m.genres)-1)
	}
}

func (m *AppModel) loadSelectedAlbumTracks() {
	if len(m.albums) == 0 {
		return
	}
	alb := m.albums[m.albumCursor]
	tracks, err := m.store.ListTracksByAlbum(alb.ID)
	if err != nil {
		m.statusMsg = fmt.Sprintf("トラック読込エラー: %v", err)
		return
	}
	m.tracks = tracks
	m.trackCursor = 0
	for _, tr := range tracks {
		props, err := m.store.GetProposalsByTrack(tr.ID)
		if err == nil {
			m.proposals[tr.ID] = props
			for i, p := range props {
				if p.CandidateIdx == tr.SelectedCand {
					m.selectedCand[tr.ID] = i
					break
				}
			}
		}
	}
}

func (m *AppModel) Init() tea.Cmd {
	return nil
}

func (m *AppModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case researchDoneMsg:
		m.busy = false
		if msg.err != nil {
			m.statusMsg = fmt.Sprintf("調査エラー: %v", msg.err)
		} else {
			m.statusMsg = fmt.Sprintf("調査完了: %d トラック取得 (Web参照: %dページ)", msg.count, msg.pageCount)
			if m.mode == modeTracks {
				m.loadSelectedAlbumTracks()
			}
		}
		return m, nil

	case lyricsDoneMsg:
		m.busy = false
		m.lyricCands[msg.trackID] = msg.candidates
		if len(msg.candidates) == 0 {
			m.statusMsg = "歌詞候補が見つかりませんでした（? または / で保留にできます）"
		} else {
			m.statusMsg = fmt.Sprintf("歌詞候補を %d 件取得しました（1-%d で選択 / Enter で承認）", len(msg.candidates), len(msg.candidates))
		}
		return m, nil

	case applyDoneMsg:
		m.busy = false
		m.mode = modeTracks
		if msg.err != nil {
			m.statusMsg = fmt.Sprintf("書込エラー: %v", msg.err)
		} else {
			m.statusMsg = fmt.Sprintf("書込完了: %dファイル更新 (承認:%d, 保留HOLD:%d)", msg.res.FilesModified, msg.res.TracksUpdated, msg.res.TracksHeld)
			m.loadSelectedAlbumTracks()
			m.reloadAlbums()
		}
		return m, nil

	case undoDoneMsg:
		m.busy = false
		if msg.err != nil {
			m.statusMsg = fmt.Sprintf("Undoエラー: %v", msg.err)
		} else if msg.restored == 0 {
			m.statusMsg = "Undo対象のバックアップがありません"
		} else {
			m.statusMsg = fmt.Sprintf("Undo完了: %dファイルを復元しました", msg.restored)
		}
		return m, nil

	case tea.KeyMsg:
		if m.mode == modeFilter {
			return m.handleFilterKey(msg)
		}
		if m.mode == modeConfirmApply {
			return m.handleConfirmApplyKey(msg)
		}
		return m.handleNormalKey(msg)
	}
	return m, nil
}

func (m *AppModel) handleFilterKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEnter:
		m.mode = modeAlbums
		m.reloadAlbums()
		m.statusMsg = fmt.Sprintf("フィルタ適用: %q (%d件)", m.filterText, len(m.albums))
	case tea.KeyEsc:
		m.mode = modeAlbums
	case tea.KeyBackspace:
		runes := []rune(m.filterText)
		if len(runes) > 0 {
			m.filterText = string(runes[:len(runes)-1])
		}
	default:
		if msg.Type == tea.KeyRunes {
			m.filterText += string(msg.Runes)
		}
	}
	return m, nil
}

func (m *AppModel) handleConfirmApplyKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "enter", "y":
		if len(m.albums) == 0 {
			m.mode = modeAlbums
			return m, nil
		}
		alb := m.albums[m.albumCursor]
		m.busy = true
		m.statusMsg = "バックアップ作成＆FLAC書込中..."
		return m, func() tea.Msg {
			res, err := apply.ApplyAlbumChanges(m.store, m.cfg, alb.ID)
			return applyDoneMsg{res: res, err: err}
		}
	case "esc", "n":
		m.mode = modeTracks
		m.statusMsg = "書込をキャンセルしました"
	}
	return m, nil
}

func (m *AppModel) handleNormalKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "q", "ctrl+c":
		return m, tea.Quit

	case "ctrl+f":
		m.mode = modeFilter
		m.statusMsg = "フィルタ入力中 (Enterで確定 / Escでキャンセル)"
		return m, nil

	case "L":
		if m.mode == modeTracks && len(m.tracks) > 0 {
			m.mode = modeLyrics
			m.statusMsg = "【歌詞モード】 f:LRCLIB/NetEase/QQ/Genius検索 | 1-9:候補選択 | Enter:承認 | Esc:拒否 | ? or /:保留 | L:戻る"
		} else if m.mode == modeLyrics {
			m.mode = modeTracks
			m.statusMsg = "クレジット照合モードに戻りました"
		}

	case "g":
		if m.mode == modeAlbums || m.mode == modeTracks {
			m.reloadGenres()
			m.mode = modeGenres
			m.statusMsg = "【ジャンル絞込】 Enter:このジャンルで絞る | Esc:絞込解除して戻る | PgUp/PgDn:移動"
		}

	case "m":
		m.showAll = !m.showAll
		if m.mode == modeGenres {
			m.reloadGenres()
		} else {
			m.reloadAlbums()
		}
		if m.showAll {
			m.statusMsg = "表示モード: 【全表示】（判定済み含む）"
		} else {
			m.statusMsg = "表示モード: 【通常】（未判定・保留のみ表示）"
		}

	case "pgdown":
		const step = 15
		switch m.mode {
		case modeAlbums:
			if len(m.albums) > 0 {
				m.albumCursor = min(len(m.albums)-1, m.albumCursor+step)
			}
		case modeGenres:
			if len(m.genres) > 0 {
				m.genreCursor = min(len(m.genres)-1, m.genreCursor+step)
			}
		case modeTracks, modeLyrics:
			if len(m.tracks) > 0 {
				m.trackCursor = min(len(m.tracks)-1, m.trackCursor+step)
			}
		}

	case "pgup":
		const step = 15
		switch m.mode {
		case modeAlbums:
			m.albumCursor = max(0, m.albumCursor-step)
		case modeGenres:
			m.genreCursor = max(0, m.genreCursor-step)
		case modeTracks, modeLyrics:
			m.trackCursor = max(0, m.trackCursor-step)
		}

	case "j", "down":
		if m.mode == modeAlbums && m.albumCursor < len(m.albums)-1 {
			m.albumCursor++
		} else if m.mode == modeGenres && m.genreCursor < len(m.genres)-1 {
			m.genreCursor++
		} else if (m.mode == modeTracks || m.mode == modeLyrics) && m.trackCursor < len(m.tracks)-1 {
			m.trackCursor++
		}

	case "k", "up":
		if m.mode == modeAlbums && m.albumCursor > 0 {
			m.albumCursor--
		} else if m.mode == modeGenres && m.genreCursor > 0 {
			m.genreCursor--
		} else if (m.mode == modeTracks || m.mode == modeLyrics) && m.trackCursor > 0 {
			m.trackCursor--
		}

	case "enter":
		if m.mode == modeGenres && len(m.genres) > 0 {
			m.activeGenre = m.genres[m.genreCursor].Genre
			m.albumCursor = 0
			m.mode = modeAlbums
			m.reloadAlbums()
			m.statusMsg = fmt.Sprintf("ジャンル絞込中: %s (%d件) [gで変更 / Escで解除]", m.activeGenre, len(m.albums))
		} else if m.mode == modeAlbums && len(m.albums) > 0 {
			m.loadSelectedAlbumTracks()
			m.mode = modeTracks
		} else if m.mode == modeTracks && len(m.tracks) > 0 {
			tr := &m.tracks[m.trackCursor]
			if err := m.store.UpdateTrackStatus(tr.ID, model.StatusApproved); err != nil {
				m.statusMsg = fmt.Sprintf("DB保存エラー: %v", err)
				return m, nil
			}
			tr.Status = model.StatusApproved
			m.statusMsg = fmt.Sprintf("承認: Track %02d %s", tr.TrackNumber, tr.Title)
			if m.trackCursor < len(m.tracks)-1 {
				m.trackCursor++
			}
		}

	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		if m.mode == modeLyrics && len(m.tracks) > 0 {
			idx := int(key[0] - '1')
			tr := &m.tracks[m.trackCursor]
			cands := m.lyricCands[tr.ID]
			if idx < len(cands) {
				m.lyricSelected[tr.ID] = idx
				m.statusMsg = fmt.Sprintf("歌詞候補%d (%s) を選択しました [Enterで承認]", idx+1, cands[idx].Source)
			}
		} else if m.mode == modeTracks && len(m.tracks) > 0 {
			idx := int(key[0] - '1')
			tr := &m.tracks[m.trackCursor]
			props := m.proposals[tr.ID]
			if idx < len(props) {
				if err := m.store.SelectCandidate(tr.ID, props[idx].CandidateIdx); err != nil {
					m.statusMsg = fmt.Sprintf("候補選択DB保存エラー: %v", err)
					return m, nil
				}
				if err := m.store.UpdateTrackStatus(tr.ID, model.StatusApproved); err != nil {
					m.statusMsg = fmt.Sprintf("承認DB保存エラー: %v", err)
					return m, nil
				}
				m.selectedCand[tr.ID] = idx
				tr.SelectedCand = props[idx].CandidateIdx
				tr.Status = model.StatusApproved
				m.statusMsg = fmt.Sprintf("候補%dを選択＆承認: Track %02d", idx+1, tr.TrackNumber)
			} else {
				m.statusMsg = fmt.Sprintf("候補%dは存在しません", idx+1)
			}
		}

	case "esc":
		if m.mode == modeGenres {
			m.activeGenre = ""
			m.mode = modeAlbums
			m.reloadAlbums()
			m.statusMsg = "ジャンル絞込を解除しました"
		} else if m.mode == modeAlbums && m.activeGenre != "" {
			m.activeGenre = ""
			m.reloadAlbums()
			m.statusMsg = "ジャンル絞込を解除しました"
		} else if m.mode == modeTracks && len(m.tracks) > 0 {
			tr := &m.tracks[m.trackCursor]
			if err := m.store.UpdateTrackStatus(tr.ID, model.StatusRejected); err != nil {
				m.statusMsg = fmt.Sprintf("DB保存エラー: %v", err)
				return m, nil
			}
			tr.Status = model.StatusRejected
			m.statusMsg = fmt.Sprintf("拒否(現状維持): Track %02d %s", tr.TrackNumber, tr.Title)
		}

	case "backspace", "left", "h":
		if m.mode == modeTracks {
			m.mode = modeAlbums
			m.reloadAlbums()
		}

	case "?", "/":
		if m.mode == modeTracks && len(m.tracks) > 0 {
			tr := &m.tracks[m.trackCursor]
			if err := m.store.UpdateTrackStatus(tr.ID, model.StatusHold); err != nil {
				m.statusMsg = fmt.Sprintf("DB保存エラー: %v", err)
				return m, nil
			}
			tr.Status = model.StatusHold
			m.statusMsg = fmt.Sprintf("保留(HOLDタグ予約): Track %02d %s", tr.TrackNumber, tr.Title)
			if m.trackCursor < len(m.tracks)-1 {
				m.trackCursor++
			}
		}

	case "f":
		if !m.busy && m.mode == modeLyrics && len(m.tracks) > 0 {
			tr := m.tracks[m.trackCursor]
			alb := m.albums[m.albumCursor]
			m.busy = true
			m.statusMsg = fmt.Sprintf("歌詞検索中 (LRCLIB/NetEase/QQ/Genius): %s - %s ...", tr.Artist, tr.Title)
			return m, func() tea.Msg {
				cands := m.lyrics.FetchAll(context.Background(), tr.Artist, tr.Title, alb.Title)
				return lyricsDoneMsg{trackID: tr.ID, candidates: cands}
			}
		} else if !m.busy && len(m.albums) > 0 {
			alb := m.albums[m.albumCursor]
			m.busy = true
			m.statusMsg = fmt.Sprintf("Go検索 + Ollama(%s) で調査中: %s ...", m.cfg.Ollama.Model, alb.Title)
			return m, m.runResearchCmd(alb)
		}

	case "w":
		if !m.busy && m.mode == modeTracks && len(m.tracks) > 0 {
			m.mode = modeConfirmApply
			m.statusMsg = "承認済み＆保留(HOLD)をFLACへ書き戻しますか？ [Enter/y: 実行, Esc/n: キャンセル]"
		}

	case "u":
		if !m.busy {
			m.busy = true
			m.statusMsg = "直前の書込バッチをUndo中..."
			return m, func() tea.Msg {
				n, err := apply.UndoLatestBatch(m.store, m.cfg.MetaflacPath)
				return undoDoneMsg{restored: n, err: err}
			}
		}
	}

	return m, nil
}

func (m *AppModel) runResearchCmd(alb model.Album) tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()
		tracks, err := m.store.ListTracksByAlbum(alb.ID)
		if err != nil {
			return researchDoneMsg{albumID: alb.ID, err: err}
		}

		var mbid string
		for _, tr := range tracks {
			if v := tr.Tags.First("MUSICBRAINZ_ALBUMID"); v != "" {
				mbid = v
				break
			}
		}

		query := strings.TrimSpace(fmt.Sprintf(`%s %s`, alb.Artist, alb.Title))
		pages, _ := m.searcher.SearchAndFetchWithMBID(ctx, query, mbid)

		proposals, err := m.ollama.ResearchAlbum(ctx, alb, tracks, pages)
		if err != nil {
			return researchDoneMsg{albumID: alb.ID, err: err}
		}
		for _, p := range proposals {
			if err := m.store.SaveProposal(p); err != nil {
				return researchDoneMsg{albumID: alb.ID, err: fmt.Errorf("DB保存エラー: %w", err)}
			}
		}
		return researchDoneMsg{albumID: alb.ID, count: len(proposals), pageCount: len(pages)}
	}
}

func (m *AppModel) View() string {
	var b strings.Builder

	header := titleStyle.Render("flac_tagger — FLAC/CUESHEET クレジット照合 TUI")
	if m.busy {
		header += "  [処理中...]"
	}
	b.WriteString(header + "\n")

	if m.mode == modeFilter {
		b.WriteString(fmt.Sprintf("フィルタ検索: %s_\n\n", m.filterText))
	}

	if m.mode == modeAlbums {
		b.WriteString(m.renderAlbumList())
	} else if m.mode == modeGenres {
		b.WriteString(m.renderGenreList())
	} else if m.mode == modeLyrics {
		b.WriteString(m.renderLyricsView())
	} else {
		b.WriteString(m.renderTrackReview())
	}

	wrapWidth := m.width - 2
	if wrapWidth < 40 {
		wrapWidth = 80
	}
	b.WriteString("\n" + helpStyle.Width(wrapWidth).Render(m.statusMsg) + "\n")
	return b.String()
}

func (m *AppModel) renderAlbumList() string {
	modeLabel := "通常(未判定のみ)"
	if m.showAll {
		modeLabel = "全表示"
	}
	genreLabel := "すべて"
	if m.activeGenre != "" {
		genreLabel = m.activeGenre
	}
	if len(m.albums) == 0 {
		return fmt.Sprintf("表示対象がありません（モード:%s / ジャンル:%s）。[m]で全表示切替、[g]でジャンル変更できます。\n", modeLabel, genreLabel)
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("アルバム一覧 (%d件) | モード: %s | ジャンル: %s  [m:切替 / g:ジャンル / PgUp・PgDn:移動]\n\n", len(m.albums), modeLabel, genreLabel))

	start := max(0, m.albumCursor-10)
	end := min(len(m.albums), start+20)
	for i := start; i < end; i++ {
		a := m.albums[i]
		cueMark := "FLAC"
		if a.HasCueSheet {
			cueMark = "CUE "
		}
		line := fmt.Sprintf("[%s] %s (%2d曲) %s - %s", statusBadge(a.Status), cueMark, a.TrackCount, a.Artist, a.Title)
		if i == m.albumCursor {
			b.WriteString(selectedStyle.Render("> "+line) + "\n")
		} else {
			b.WriteString("  " + line + "\n")
		}
	}
	return b.String()
}

func (m *AppModel) renderGenreList() string {
	if len(m.genres) == 0 {
		return "ジャンルがありません。[Esc] で戻ります。\n"
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("ジャンル一覧 (%d種)  [Enter: このジャンルで絞込 / Esc: 解除して戻る / PgUp・PgDn: 移動]\n\n", len(m.genres)))

	start := max(0, m.genreCursor-10)
	end := min(len(m.genres), start+20)
	for i := start; i < end; i++ {
		g := m.genres[i]
		line := fmt.Sprintf("%-30s (%d アルバム)", g.Genre, g.Count)
		if i == m.genreCursor {
			b.WriteString(selectedStyle.Render("> "+line) + "\n")
		} else {
			b.WriteString("  " + line + "\n")
		}
	}
	return b.String()
}

func (m *AppModel) renderTrackReview() string {
	if len(m.tracks) == 0 {
		return "トラックがありません。[Backspace] で戻ります。\n"
	}
	alb := m.albums[m.albumCursor]
	tr := m.tracks[m.trackCursor]
	props := m.proposals[tr.ID]
	candIdx := m.selectedCand[tr.ID]
	var activeProp *model.TrackProposal
	if len(props) > 0 && candIdx < len(props) {
		activeProp = &props[candIdx]
	}

	// 上部ペイン: 選択中トラックのタグ詳細・Diff・根拠URL
	var top strings.Builder
	top.WriteString(titleStyle.Render(fmt.Sprintf("Track %02d: %s  (%s - %s)", tr.TrackNumber, tr.Title, alb.Artist, alb.Title)) + "\n")
	if activeProp != nil {
		top.WriteString(fmt.Sprintf("候補 %d/%d | 確信度: %s | Model: %s\n", candIdx+1, len(props), activeProp.Confidence, activeProp.ModelName))
		diffs := diff.CompareTags(tr.Tags, activeProp.Proposed)
		for _, d := range diffs {
			cur := strings.Join(d.Current, "; ")
			prop := strings.Join(d.Proposed, "; ")
			if cur == "" {
				cur = "(空)"
			}
			if prop == "" {
				prop = "(変更なし)"
			}
			if d.Changed && len(d.Proposed) > 0 {
				top.WriteString(fmt.Sprintf("%-10s: %s  ->  %s\n", d.Field, diffOldStyle.Render(cur), diffAddStyle.Render(prop)))
			} else {
				top.WriteString(fmt.Sprintf("%-10s: %s\n", d.Field, cur))
			}
		}
		if activeProp.Notes != "" {
			top.WriteString("メモ: " + activeProp.Notes + "\n")
		}
		if len(activeProp.EvidenceURLs) > 0 {
			top.WriteString("根拠URL: " + strings.Join(activeProp.EvidenceURLs, " | ") + "\n")
		}
	} else {
		top.WriteString("未調査です。[f] キーで Go検索 + LLM 調査を実行できます。\n")
		for _, field := range model.TargetFields {
			top.WriteString(fmt.Sprintf("%-10s: %s\n", field, tr.Tags.Joined(field)))
		}
	}

	if m.mode == modeConfirmApply {
		top.WriteString(holdStyle.Render("★ 承認済み＆HOLDをFLACに書き戻しますか？ [Enter/y] 実行 / [Esc/n] キャンセル") + "\n")
	}

	// 下部ペイン: トラック一覧（スクロール対応）
	var bottom strings.Builder
	bottom.WriteString(fmt.Sprintf("トラック一覧 (%d/%d)  [Enter:承認 / 1-9:候補 / Esc:拒否 / ? or /:保留 / L:歌詞 / Backspace:戻る]\n", m.trackCursor+1, len(m.tracks)))
	start := max(0, m.trackCursor-5)
	end := min(len(m.tracks), start+12)
	for i := start; i < end; i++ {
		item := m.tracks[i]
		line := fmt.Sprintf("[%s] %02d. %s", statusBadge(item.Status), item.TrackNumber, item.Title)
		if i == m.trackCursor {
			bottom.WriteString(selectedStyle.Render("> "+line) + "\n")
		} else {
			bottom.WriteString("  " + line + "\n")
		}
	}

	return lipgloss.JoinVertical(
		lipgloss.Left,
		paneStyle.Render(top.String()),
		paneStyle.Render(bottom.String()),
	)
}

func (m *AppModel) renderLyricsView() string {
	if len(m.tracks) == 0 {
		return "トラックがありません。[L] で戻ります。\n"
	}
	alb := m.albums[m.albumCursor]
	tr := m.tracks[m.trackCursor]
	cands := m.lyricCands[tr.ID]
	sel := m.lyricSelected[tr.ID]

	var b strings.Builder
	b.WriteString(titleStyle.Render(fmt.Sprintf("【歌詞モード】 %s - %s (Genre: %s)", alb.Artist, alb.Title, alb.Genre)) + "\n")
	b.WriteString(fmt.Sprintf("Track %02d: %s  [j/k: 曲移動 | f: 歌詞検索 | 1-9: 候補切替 | L: クレジット画面へ戻る]\n\n", tr.TrackNumber, tr.Title))

	if len(cands) == 0 {
		b.WriteString("未取得です。[f] キーで LRCLIB / NetEase / QQ Music / Genius を順番に検索します。\n")
		return paneStyle.Render(b.String())
	}

	for i, c := range cands {
		prefix := "  "
		if i == sel {
			prefix = "> "
		}
		b.WriteString(fmt.Sprintf("%s[%d] (%s) %s - %s  %s\n", prefix, i+1, c.Source, c.Artist, c.Title, c.URL))
	}
	if sel < len(cands) {
		preview := cands[sel].BestText()
		if preview == "" {
			preview = "(本文プレビューなし — 上記URLを参照)"
		} else if len([]rune(preview)) > 600 {
			preview = string([]rune(preview)[:600]) + "\n..."
		}
		b.WriteString("\n--- 歌詞プレビュー ---\n" + preview + "\n")
	}
	return paneStyle.Render(b.String())
}

func statusBadge(s model.ReviewStatus) string {
	switch s {
	case model.StatusApproved:
		return "A"
	case model.StatusRejected:
		return "R"
	case model.StatusHold:
		return "H"
	case model.StatusApplied:
		return "✓"
	default:
		return " "
	}
}
