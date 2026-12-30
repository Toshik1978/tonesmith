package testutil

import (
	"cmp"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite" // the driver of the database that Calibre keeps
)

// calibreSchema holds the tables and columns of a Calibre library that are read, and no others.
const calibreSchema = `
CREATE TABLE books (id INTEGER PRIMARY KEY, title TEXT NOT NULL DEFAULT 'Unknown', sort TEXT, author_sort TEXT,
	uuid TEXT, timestamp TIMESTAMP, pubdate TIMESTAMP, last_modified TIMESTAMP NOT NULL DEFAULT '',
	series_index REAL NOT NULL DEFAULT 1, path TEXT NOT NULL DEFAULT '', has_cover BOOL DEFAULT 0);
CREATE TABLE authors (id INTEGER PRIMARY KEY, name TEXT NOT NULL, sort TEXT);
CREATE TABLE books_authors_link (id INTEGER PRIMARY KEY, book INTEGER NOT NULL, author INTEGER NOT NULL);
CREATE TABLE tags (id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE);
CREATE TABLE books_tags_link (id INTEGER PRIMARY KEY, book INTEGER NOT NULL, tag INTEGER NOT NULL);
CREATE TABLE series (id INTEGER PRIMARY KEY, name TEXT NOT NULL);
CREATE TABLE books_series_link (id INTEGER PRIMARY KEY, book INTEGER NOT NULL, series INTEGER NOT NULL);
CREATE TABLE publishers (id INTEGER PRIMARY KEY, name TEXT NOT NULL);
CREATE TABLE books_publishers_link (id INTEGER PRIMARY KEY, book INTEGER NOT NULL, publisher INTEGER NOT NULL);
CREATE TABLE ratings (id INTEGER PRIMARY KEY, rating INTEGER);
CREATE TABLE books_ratings_link (id INTEGER PRIMARY KEY, book INTEGER NOT NULL, rating INTEGER NOT NULL);
CREATE TABLE languages (id INTEGER PRIMARY KEY, lang_code TEXT NOT NULL);
CREATE TABLE books_languages_link (id INTEGER PRIMARY KEY, book INTEGER NOT NULL, lang_code INTEGER NOT NULL,
	item_order INTEGER NOT NULL DEFAULT 0);
CREATE TABLE comments (id INTEGER PRIMARY KEY, book INTEGER NOT NULL, text TEXT NOT NULL);
CREATE TABLE identifiers (id INTEGER PRIMARY KEY, book INTEGER NOT NULL, type TEXT NOT NULL, val TEXT NOT NULL);
CREATE TABLE data (id INTEGER PRIMARY KEY, book INTEGER NOT NULL, format TEXT NOT NULL,
	uncompressed_size INTEGER NOT NULL, name TEXT NOT NULL);
CREATE TABLE custom_columns (id INTEGER PRIMARY KEY, label TEXT NOT NULL, name TEXT NOT NULL,
	datatype TEXT NOT NULL, is_multiple BOOL NOT NULL DEFAULT 0, normalized BOOL NOT NULL,
	mark_for_delete BOOL NOT NULL DEFAULT 0);
`

// CalibreBook is a made-up book of a Calibre library.
type CalibreBook struct {
	UUID, Title string
	// Authors are as Calibre stores them, with a "|" for a comma.
	Authors, Tags []string
	Description   string
	// Folder is where the files lie; empty for one that is named after the title.
	Folder string
	// Formats are such as "EPUB". The file of each has the name of the title.
	Formats []string
}

// Path returns where the file of a format lies, whose ending is given in lower case.
func (b *CalibreBook) Path(ending string) string {
	return cmp.Or(b.Folder, b.Title) + "/" + b.Title + "." + ending
}

// CalibreDatabase writes the database of a Calibre library with these books into dir, in place of one that is there,
// and makes no other file. Its time of change is a second later than that of the one before.
func CalibreDatabase(tb testing.TB, dir string, books ...CalibreBook) {
	tb.Helper()

	name := filepath.Join(dir, "metadata.db")
	changed := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	if info, err := os.Stat(name); err == nil {
		changed = info.ModTime().Add(time.Second)

		if err := os.Remove(name); err != nil {
			tb.Fatalf("replacing the database of Calibre: %v", err)
		}
	}

	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: name}).String())
	if err != nil {
		tb.Fatalf("making a database of Calibre: %v", err)
	}

	exec := func(statement string, args ...any) {
		if _, execErr := db.ExecContext(tb.Context(), statement, args...); execErr != nil {
			tb.Fatalf("filling a database of Calibre: %v", execErr)
		}
	}

	exec(calibreSchema)

	for i := range books {
		books[i].store(i+1, exec)
	}

	err = errors.Join(db.Close(), os.Chtimes(name, changed, changed))
	if err != nil {
		tb.Fatalf("closing a database of Calibre: %v", err)
	}
}

// store stores the book with this number.
func (b *CalibreBook) store(id int, exec func(statement string, args ...any)) {
	exec(
		`INSERT INTO books (id, uuid, title, path) VALUES (?, ?, ?, ?)`,
		id,
		b.UUID,
		b.Title,
		cmp.Or(b.Folder, b.Title),
	)

	if b.Description != "" {
		exec(`INSERT INTO comments (book, text) VALUES (?, ?)`, id, b.Description)
	}

	for i, author := range b.Authors {
		number := 100*id + i
		exec(`INSERT INTO authors (id, name) VALUES (?, ?)`, number, author)
		exec(`INSERT INTO books_authors_link (book, author) VALUES (?, ?)`, id, number)
	}

	for _, tag := range b.Tags {
		exec(`INSERT OR IGNORE INTO tags (name) VALUES (?)`, tag)
		exec(`INSERT INTO books_tags_link (book, tag) SELECT ?, id FROM tags WHERE name = ?`, id, tag)
	}

	for _, format := range b.Formats {
		exec(`INSERT INTO data (book, format, uncompressed_size, name) VALUES (?, ?, 1, ?)`, id, format, b.Title)
	}
}
