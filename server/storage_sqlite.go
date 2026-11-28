package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const sqliteSchema = `
PRAGMA journal_mode=WAL;
PRAGMA synchronous=NORMAL;
PRAGMA foreign_keys=ON;

CREATE TABLE IF NOT EXISTS tracks (
	id TEXT PRIMARY KEY,
	title TEXT NOT NULL DEFAULT '',
	artist TEXT NOT NULL DEFAULT '',
	album TEXT NOT NULL DEFAULT '',
	year INTEGER NOT NULL DEFAULT 0,
	genre TEXT NOT NULL DEFAULT '',
	duration REAL NOT NULL DEFAULT 0,
	format TEXT NOT NULL DEFAULT '',
	is_lossless INTEGER NOT NULL DEFAULT 0,
	file_size INTEGER NOT NULL DEFAULT 0,
	has_cover INTEGER NOT NULL DEFAULT 0,
	cover_ext TEXT NOT NULL DEFAULT '',
	cover_url TEXT NOT NULL DEFAULT '',
	cover_updated_at INTEGER NOT NULL DEFAULT 0,
	online_stream_url TEXT NOT NULL DEFAULT '',
	filename TEXT NOT NULL DEFAULT '',
	original_name TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL DEFAULT '',
	sort_order INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS playlists (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	track_ids TEXT NOT NULL DEFAULT '[]',
	created_at TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL DEFAULT ''
);

CREATE VIRTUAL TABLE IF NOT EXISTS tracks_fts USING fts5(
	track_id UNINDEXED,
	title,
	artist,
	album,
	genre
);

CREATE TRIGGER IF NOT EXISTS tracks_ai AFTER INSERT ON tracks BEGIN
	INSERT INTO tracks_fts(track_id, title, artist, album, genre)
	VALUES (new.id, new.title, new.artist, new.album, new.genre);
END;

CREATE TRIGGER IF NOT EXISTS tracks_au AFTER UPDATE ON tracks BEGIN
	DELETE FROM tracks_fts WHERE track_id = old.id;
	INSERT INTO tracks_fts(track_id, title, artist, album, genre)
	VALUES (new.id, new.title, new.artist, new.album, new.genre);
END;

CREATE TRIGGER IF NOT EXISTS tracks_ad AFTER DELETE ON tracks BEGIN
	DELETE FROM tracks_fts WHERE track_id = old.id;
END;
`

func openSQLiteDB(dbPath string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)

	if _, err := db.Exec(sqliteSchema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init sqlite schema: %w", err)
	}

	return db, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Storage) initSQLiteLocked() error {
	dbPath := filepath.Join(s.baseDir, "library.db")
	db, err := openSQLiteDB(dbPath)
	if err != nil {
		return err
	}
	s.db = db

	if err := s.migrateLibraryJSONLocked(); err != nil {
		return err
	}

	return s.loadTracksFromSQLiteLocked()
}

func (s *Storage) migrateLibraryJSONLocked() error {
	if s.db == nil {
		return nil
	}

	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM tracks`).Scan(&count); err != nil {
		return fmt.Errorf("count tracks: %w", err)
	}
	if count > 0 {
		return nil
	}

	data, err := os.ReadFile(s.libFile)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read library.json: %w", err)
	}

	var tracks []Track
	if err := json.Unmarshal(data, &tracks); err != nil {
		return fmt.Errorf("unmarshal library.json: %w", err)
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin migration tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	stmt, err := tx.Prepare(`
		INSERT OR REPLACE INTO tracks (
			id, title, artist, album, year, genre, duration, format,
			is_lossless, file_size, has_cover, cover_ext, cover_url,
			cover_updated_at, online_stream_url, filename, original_name,
			created_at, sort_order
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return fmt.Errorf("prepare migration insert: %w", err)
	}
	defer stmt.Close()

	for i, t := range tracks {
		createdAt := ""
		if !t.CreatedAt.IsZero() {
			createdAt = t.CreatedAt.UTC().Format(time.RFC3339Nano)
		}
		if _, err := stmt.Exec(
			t.ID, t.Title, t.Artist, t.Album, t.Year, t.Genre, t.Duration, t.Format,
			boolToInt(t.IsLossless), t.FileSize, boolToInt(t.HasCover), t.CoverExt, t.CoverURL,
			t.CoverUpdatedAt, t.OnlineStreamURL, t.Filename, t.OriginalName,
			createdAt, i,
		); err != nil {
			return fmt.Errorf("insert migrated track %s: %w", t.ID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration tx: %w", err)
	}

	bakPath := s.libFile + ".bak"
	_ = os.Remove(bakPath)
	if err := os.Rename(s.libFile, bakPath); err != nil {
		return fmt.Errorf("backup library.json: %w", err)
	}

	return nil
}

func scanTrackRow(scanner interface{ Scan(dest ...any) error }) (Track, error) {
	var t Track
	var isLossless, hasCover int
	var createdAtStr string

	err := scanner.Scan(
		&t.ID, &t.Title, &t.Artist, &t.Album, &t.Year, &t.Genre, &t.Duration, &t.Format,
		&isLossless, &t.FileSize, &hasCover, &t.CoverExt, &t.CoverURL,
		&t.CoverUpdatedAt, &t.OnlineStreamURL, &t.Filename, &t.OriginalName,
		&createdAtStr,
	)
	if err != nil {
		return t, err
	}

	t.IsLossless = isLossless != 0
	t.HasCover = hasCover != 0
	if createdAtStr != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, createdAtStr); err == nil {
			t.CreatedAt = parsed
		}
	}
	return t, nil
}

func (s *Storage) loadTracksFromSQLiteLocked() error {
	rows, err := s.db.Query(`
		SELECT id, title, artist, album, year, genre, duration, format,
		       is_lossless, file_size, has_cover, cover_ext, cover_url,
		       cover_updated_at, online_stream_url, filename, original_name,
		       created_at
		FROM tracks
		ORDER BY sort_order ASC, created_at ASC
	`)
	if err != nil {
		return fmt.Errorf("query tracks: %w", err)
	}
	defer rows.Close()

	s.tracks = make(map[string]Track)
	s.order = make([]string, 0)

	for rows.Next() {
		t, err := scanTrackRow(rows)
		if err != nil {
			return fmt.Errorf("scan track: %w", err)
		}
		s.tracks[t.ID] = t
		s.order = append(s.order, t.ID)
	}

	return rows.Err()
}

func (s *Storage) upsertTrackSQLiteLocked(t Track, sortOrder int) error {
	if s.db == nil {
		return nil
	}
	createdAt := ""
	if !t.CreatedAt.IsZero() {
		createdAt = t.CreatedAt.UTC().Format(time.RFC3339Nano)
	}
	_, err := s.db.Exec(`
		INSERT OR REPLACE INTO tracks (
			id, title, artist, album, year, genre, duration, format,
			is_lossless, file_size, has_cover, cover_ext, cover_url,
			cover_updated_at, online_stream_url, filename, original_name,
			created_at, sort_order
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		t.ID, t.Title, t.Artist, t.Album, t.Year, t.Genre, t.Duration, t.Format,
		boolToInt(t.IsLossless), t.FileSize, boolToInt(t.HasCover), t.CoverExt, t.CoverURL,
		t.CoverUpdatedAt, t.OnlineStreamURL, t.Filename, t.OriginalName,
		createdAt, sortOrder,
	)
	return err
}

func (s *Storage) deleteTrackSQLiteLocked(id string) error {
	if s.db == nil {
		return nil
	}
	_, err := s.db.Exec(`DELETE FROM tracks WHERE id = ?`, id)
	return err
}

func (s *Storage) reorderTracksSQLiteLocked(order []string) error {
	if s.db == nil {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback()
	}()

	stmt, err := tx.Prepare(`UPDATE tracks SET sort_order = ? WHERE id = ?`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for i, id := range order {
		if _, err := stmt.Exec(i, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func buildFTSQuery(raw string) string {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return ""
	}
	terms := make([]string, 0, len(fields))
	for _, f := range fields {
		clean := strings.ReplaceAll(f, `"`, `""`)
		if clean != "" {
			terms = append(terms, `"`+clean+`"*`)
		}
	}
	return strings.Join(terms, " ")
}

func (s *Storage) SearchTracks(query string) []Track {
	q := strings.TrimSpace(query)
	if q == "" {
		return s.GetTracks()
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	if s.db != nil {
		ftsQ := buildFTSQuery(q)
		if ftsQ != "" {
			rows, err := s.db.Query(`
				SELECT t.id, t.title, t.artist, t.album, t.year, t.genre, t.duration, t.format,
				       t.is_lossless, t.file_size, t.has_cover, t.cover_ext, t.cover_url,
				       t.cover_updated_at, t.online_stream_url, t.filename, t.original_name,
				       t.created_at
				FROM tracks t
				JOIN tracks_fts f ON t.id = f.track_id
				WHERE tracks_fts MATCH ?
				ORDER BY bm25(tracks_fts)
			`, ftsQ)
			if err == nil {
				defer rows.Close()
				res := make([]Track, 0)
				for rows.Next() {
					if t, err := scanTrackRow(rows); err == nil {
						res = append(res, t)
					}
				}
				return res
			}
		}
	}

	// Fallback in-memory search
	lowerQ := strings.ToLower(q)
	res := make([]Track, 0)
	for _, id := range s.order {
		t, ok := s.tracks[id]
		if !ok {
			continue
		}
		if strings.Contains(strings.ToLower(t.Title), lowerQ) ||
			strings.Contains(strings.ToLower(t.Artist), lowerQ) ||
			strings.Contains(strings.ToLower(t.Album), lowerQ) ||
			strings.Contains(strings.ToLower(t.Genre), lowerQ) {
			res = append(res, t)
		}
	}
	return res
}
