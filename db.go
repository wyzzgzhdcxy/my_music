package main

import (
	"database/sql"
	"log"
	"os"
	"path/filepath"

	"github.com/wyzzgzhdcxy/wcj-go-common/core"

	_ "modernc.org/sqlite"
)

// lyricDBDir 歌词库所在目录：统一数据目录（Windows: D:\myData，Linux: /home/myData）。
// 旧位置（%LOCALAPPDATA%\my_music\lyrics.db）有库而新位置没有时，一次性拷过来。
func lyricDBDir() string {
	dir := core.GetDBRootFilepath()
	if err := os.MkdirAll(dir, 0755); err != nil {
		log.Printf("[歌词DB] 创建统一数据目录失败: %v", err)
	}
	newPath := filepath.Join(dir, "lyrics.db")
	if _, err := os.Stat(newPath); err != nil {
		oldPath := filepath.Join(getDataDir(), "lyrics.db")
		if _, err := os.Stat(oldPath); err == nil {
			if data, rerr := os.ReadFile(oldPath); rerr == nil {
				if werr := os.WriteFile(newPath, data, 0o644); werr == nil {
					log.Printf("[歌词DB] 库已从旧位置迁移: %s -> %s", oldPath, newPath)
				}
			}
		}
	}
	return dir
}

func openLyricDB(dataDir string) (*sql.DB, error) {
	dbPath := filepath.Join(dataDir, "lyrics.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, err
	}

	db.SetMaxOpenConns(1) // SQLite is single-writer

	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS lyrics (
		filename TEXT NOT NULL UNIQUE,
		content TEXT NOT NULL,
		created_at INTEGER DEFAULT (strftime('%s', 'now'))
	)`)
	if err != nil {
		db.Close()
		return nil, err
	}

	log.Printf("[歌词DB] 数据库已打开: %s", dbPath)
	return db, nil
}

func getLyricFromDB(db *sql.DB, filename string) string {
	var content string
	err := db.QueryRow(
		"SELECT content FROM lyrics WHERE filename = ?",
		filename,
	).Scan(&content)
	if err != nil {
		return ""
	}
	log.Printf("[歌词DB] 命中: %s", filename)
	return content
}

func saveLyricToDB(db *sql.DB, filename, content string) {
	_, err := db.Exec(
		"INSERT OR REPLACE INTO lyrics (filename, content) VALUES (?, ?)",
		filename, content,
	)
	if err != nil {
		log.Printf("[歌词DB] 保存失败: %s, err=%v", filename, err)
		return
	}
	log.Printf("[歌词DB] 已保存: %s", filename)
}
