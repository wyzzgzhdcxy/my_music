package main

import (
	"database/sql"
	"log"
	"os"
	"path/filepath"
	"time"

	"my_music/internal/wcj-go-common/core"

	_ "modernc.org/sqlite"
)

// lyricDBDir 歌词库所在目录：统一数据目录（Windows: D:\myData，Linux: /home/myData）。
// 旧位置（%LOCALAPPDATA%\my_music\lyrics.db）有库而新位置没有时，一次性拷过来。
func lyricDBDir() string {
	dir := core.GetDBRootFilepath()
	if err := os.MkdirAll(dir, 0o755); err != nil {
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

	// busy_timeout 避免并发写直接报 "database is locked"；WAL 让读写不互相阻塞。
	if _, err = db.Exec(`PRAGMA busy_timeout = 5000; PRAGMA journal_mode = WAL;`); err != nil {
		log.Printf("[歌词DB] 设置 PRAGMA 失败: %v", err)
	}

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

// lyricDBKey 用完整路径做歌词库键，避免不同目录下同名歌曲互相覆盖。
// 旧版用纯文件名做键，读取时由 getLyricFromDB 兼容查询。
func lyricDBKey(musicPath string) string {
	if musicPath == "" {
		return ""
	}
	abs, err := filepath.Abs(musicPath)
	if err != nil {
		abs = musicPath
	}
	return filepath.ToSlash(filepath.Clean(abs))
}

// getLyricFromDB 按候选键顺序查找，命中即返回；兼容旧版纯文件名键。
func getLyricFromDB(db *sql.DB, keys ...string) string {
	var content string
	for _, key := range keys {
		if key == "" {
			continue
		}
		err := db.QueryRow(
			"SELECT content FROM lyrics WHERE filename = ?",
			key,
		).Scan(&content)
		if err == nil {
			log.Printf("[歌词DB] 命中: %s", key)
			return content
		}
	}
	return ""
}

func saveLyricToDB(db *sql.DB, key, content string) {
	if key == "" {
		return
	}
	for attempt := 0; attempt < 2; attempt++ {
		_, err := db.Exec(
			"INSERT OR REPLACE INTO lyrics (filename, content) VALUES (?, ?)",
			key, content,
		)
		if err == nil {
			log.Printf("[歌词DB] 已保存: %s", key)
			return
		}
		log.Printf("[歌词DB] 保存失败(%d): %s, err=%v", attempt+1, key, err)
		time.Sleep(50 * time.Millisecond)
	}
}
