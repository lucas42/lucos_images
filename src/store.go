package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"
)

const schema = `
CREATE TABLE IF NOT EXISTS image (
	sha256 TEXT PRIMARY KEY,
	web_content_type TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS provenance (
	sha256 TEXT NOT NULL REFERENCES image (sha256),
	source_uri TEXT NOT NULL,
	provenance TEXT NOT NULL,
	source_system TEXT NOT NULL,
	uploaded_at TEXT NOT NULL,
	UNIQUE (sha256, source_uri, provenance, source_system)
);`

type record struct {
	sourceURI, provenance, sourceSystem string
}

type store struct {
	db    *sql.DB
	files string
}

// Originals are kept apart from the web versions, which are the only files ever served.
func (s store) originalPath(sha string) string { return filepath.Join(s.files, "originals", sha) }
func (s store) webPath(sha string) string      { return filepath.Join(s.files, "web", sha) }

func newStore(db *sql.DB, files string) (store, error) {
	s := store{db, files}
	for _, dir := range []string{filepath.Join(files, "originals"), filepath.Join(files, "web")} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return s, err
		}
	}
	_, err := db.Exec(schema)
	return s, err
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// writeFile puts a file in place all at once, and makes sure it's on disk before the database refers to it.
func writeFile(path string, content []byte) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".new-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	if _, err := temp.Write(content); err != nil {
		return err
	}
	if err := temp.Sync(); err != nil {
		return err
	}
	if err := os.Rename(temp.Name(), path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// add stores an image, if it's new or has lost a file, along with its provenance.
// It reports whether the image was new.
func (s store) add(sha string, original []byte, r record) (bool, error) {
	var contentType string
	err := s.db.QueryRow("SELECT web_content_type FROM image WHERE sha256 = ?", sha).Scan(&contentType)
	if err != nil && err != sql.ErrNoRows {
		return false, err
	}
	isNew := err == sql.ErrNoRows
	if isNew || !exists(s.originalPath(sha)) || !exists(s.webPath(sha)) {
		web, webType, err := webVersion(original)
		if err != nil {
			return false, err
		}
		contentType = webType
		if err := writeFile(s.originalPath(sha), original); err != nil {
			return false, err
		}
		if err := writeFile(s.webPath(sha), web); err != nil {
			return false, err
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("INSERT INTO image (sha256, web_content_type) VALUES (?, ?) ON CONFLICT (sha256) DO UPDATE SET web_content_type = excluded.web_content_type", sha, contentType); err != nil {
		return false, err
	}
	if _, err := tx.Exec("INSERT OR IGNORE INTO provenance VALUES (?, ?, ?, ?, ?)", sha, r.sourceURI, r.provenance, r.sourceSystem, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return false, err
	}
	return isNew, tx.Commit()
}

// problems counts images with no provenance and missing files. Which ones they are only goes to the log.
func (s store) problems(ctx context.Context) (noProvenance int, missingFiles int, err error) {
	// Monitoring gives /_info one second in total.
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	var fileTime time.Duration
	defer func() {
		if err != nil {
			total := time.Since(start)
			err = fmt.Errorf("after %v (database %v, files %v): %w", total, total-fileTime, fileTime, err)
		}
	}()
	rows, err := s.db.QueryContext(ctx, "SELECT sha256, EXISTS (SELECT 1 FROM provenance p WHERE p.sha256 = i.sha256) FROM image i")
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var sha string
		var hasProvenance bool
		if err = rows.Scan(&sha, &hasProvenance); err != nil {
			return
		}
		if !hasProvenance {
			noProvenance++
			log.Printf("image %s has no provenance", sha)
		}
		filesStart := time.Now()
		for _, path := range []string{s.originalPath(sha), s.webPath(sha)} {
			if !exists(path) {
				missingFiles++
				log.Printf("missing file %s", path)
			}
		}
		fileTime += time.Since(filesStart)
	}
	err = rows.Err()
	return
}
