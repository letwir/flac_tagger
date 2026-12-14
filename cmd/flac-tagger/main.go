package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/letwir/flac_tagger/internal/apply"
	"github.com/letwir/flac_tagger/internal/config"
	"github.com/letwir/flac_tagger/internal/flac"
	"github.com/letwir/flac_tagger/internal/store"
	"github.com/letwir/flac_tagger/internal/tui"
)

const Version = "v0.2.0"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	cfgPath := "config.toml"
	cfg, err := config.Load(cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "設定ファイル読込エラー (%s): %v\n", cfgPath, err)
		os.Exit(1)
	}

	subcmd := os.Args[1]
	args := os.Args[2:]

	switch subcmd {
	case "version", "--version", "-v":
		fmt.Printf("flac-tagger %s\n", Version)

	case "scan":
		targetDir, limit, err := parseScanArgs(args, cfg.MusicRoot)
		if err != nil {
			fatal(err)
		}

		st, err := store.Open(cfg.DBPath)
		if err != nil {
			fatal(err)
		}
		defer st.Close()

		fmt.Printf("スキャン開始: %s (DB: %s, limit: %d)\n", targetDir, cfg.DBPath, limit)
		stats, err := flac.ScanDirectory(st, cfg.MetaflacPath, targetDir, limit, func(s flac.ScanStats, curPath string) {
			name := filepath.Base(curPath)
			if len([]rune(name)) > 40 {
				name = string([]rune(name)[:40]) + "..."
			}
			fmt.Printf("\rスキャン中: 検出=%d / 新規=%d / スキップ=%d / トラック=%d | %-43s",
				s.TotalFiles, s.ScannedFiles, s.SkippedFiles, s.TracksAdded, name)
		})
		fmt.Println()
		if err != nil {
			fatal(err)
		}
		fmt.Printf("完了: 検出=%d, スキップ(変更なし)=%d, 新規/更新スキャン=%d, トラック登録=%d, エラー=%d\n",
			stats.TotalFiles, stats.SkippedFiles, stats.ScannedFiles, stats.TracksAdded, stats.Errors)

	case "tui":
		st, err := store.Open(cfg.DBPath)
		if err != nil {
			fatal(err)
		}
		defer st.Close()

		m := tui.NewAppModel(cfg, st)
		p := tea.NewProgram(m, tea.WithAltScreen())
		if _, err := p.Run(); err != nil {
			fatal(err)
		}

	case "undo":
		st, err := store.Open(cfg.DBPath)
		if err != nil {
			fatal(err)
		}
		defer st.Close()

		restored, err := apply.UndoLatestBatch(st, cfg.MetaflacPath)
		if err != nil {
			fatal(err)
		}
		fmt.Printf("Undo完了: %d ファイルを復元しました\n", restored)

	default:
		printUsage()
		os.Exit(1)
	}
}

func parseScanArgs(args []string, defaultDir string) (string, int, error) {
	targetDir := defaultDir
	limit := 0
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--limit" || a == "-limit":
			if i+1 >= len(args) {
				return "", 0, fmt.Errorf("--limit の値を指定してください")
			}
			n, err := strconv.Atoi(args[i+1])
			if err != nil || n < 0 {
				return "", 0, fmt.Errorf("--limit は0以上の整数を指定してください: %q", args[i+1])
			}
			limit = n
			i++
		case strings.HasPrefix(a, "--limit="):
			val := strings.TrimPrefix(a, "--limit=")
			n, err := strconv.Atoi(val)
			if err != nil || n < 0 {
				return "", 0, fmt.Errorf("--limit は0以上の整数を指定してください: %q", val)
			}
			limit = n
		case !strings.HasPrefix(a, "-"):
			targetDir = a
		}
	}
	return targetDir, limit, nil
}

func printUsage() {
	fmt.Printf(`flac-tagger %s — FLAC / 埋め込みCUESHEET クレジット照合 TUI

使い方:
  flac-tagger scan [ディレクトリ] [--limit N]   FLACを差分スキャンしてSQLiteへ登録（読み取り専用）
  flac-tagger tui                               インタラクティブTUIを起動
  flac-tagger undo                              直前の書込バッチをUndo復元
  flac-tagger version                           バージョン表示
`, Version)
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "エラー: %v\n", err)
	os.Exit(1)
}
