package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// AudiobookshelfContentItem is one book a person put on the start page. Like
// the other content tables it has no foreign key to the navigation: saving
// the navigation deletes and inserts every row, a cascade would take the
// books with it.
type AudiobookshelfContentItem struct {
	ID        string `json:"id"`
	RowID     string `json:"row_id"`
	BookID    string `json:"book_id"`
	LibraryID string `json:"library_id"`
	Title     string `json:"title"`
	Author    string `json:"author,omitempty"`
	SortOrder int    `json:"sort_order"`
	CreatedAt string `json:"created_at"`
}

const audiobookshelfContentMax = 500 // per row

var ErrAudiobookshelfContentExists = errors.New("this book is already in the row")

var audiobookshelfContentSchema = []string{
	`CREATE TABLE IF NOT EXISTS audiobookshelf_content_items(
     id TEXT PRIMARY KEY,
     row_id TEXT NOT NULL,
     book_id TEXT NOT NULL,
     library_id TEXT NOT NULL,
     title TEXT NOT NULL,
     author TEXT NOT NULL DEFAULT '',
     sort_order INTEGER NOT NULL DEFAULT 0,
     created_at TEXT NOT NULL,
     UNIQUE(row_id,book_id)
   )`,
	`CREATE INDEX IF NOT EXISTS audiobookshelf_content_items_row ON audiobookshelf_content_items(row_id,sort_order)`,
}

const audiobookshelfContentColumns = `id,row_id,book_id,library_id,title,author,sort_order,created_at`

func (s *Store) InsertAudiobookshelfContent(item AudiobookshelfContentItem) (AudiobookshelfContentItem, error) {
	if !validID.MatchString(item.RowID) {
		return AudiobookshelfContentItem{}, fmt.Errorf("invalid row_id %q", item.RowID)
	}
	item.BookID, item.LibraryID = strings.TrimSpace(item.BookID), strings.TrimSpace(item.LibraryID)
	item.Title, item.Author = strings.TrimSpace(item.Title), strings.TrimSpace(item.Author)
	if item.BookID == "" || item.LibraryID == "" || item.Title == "" {
		return AudiobookshelfContentItem{}, errors.New("book_id, library_id and title are required")
	}
	id, err := newUUIDv4()
	if err != nil {
		return AudiobookshelfContentItem{}, err
	}
	item.ID = "audiobookshelf-" + id
	item.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := s.db.Begin()
	if err != nil {
		return AudiobookshelfContentItem{}, err
	}
	defer tx.Rollback()
	var count int
	if err := tx.QueryRow(`SELECT COUNT(*),COALESCE(MAX(sort_order),0)+1 FROM audiobookshelf_content_items WHERE row_id=?`, item.RowID).Scan(&count, &item.SortOrder); err != nil {
		return AudiobookshelfContentItem{}, err
	}
	if count >= audiobookshelfContentMax {
		return AudiobookshelfContentItem{}, fmt.Errorf("a row holds at most %d books", audiobookshelfContentMax)
	}
	_, err = tx.Exec(`INSERT INTO audiobookshelf_content_items(`+audiobookshelfContentColumns+`) VALUES(?,?,?,?,?,?,?,?)`,
		item.ID, item.RowID, item.BookID, item.LibraryID, item.Title, item.Author, item.SortOrder, item.CreatedAt)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return AudiobookshelfContentItem{}, ErrAudiobookshelfContentExists
		}
		return AudiobookshelfContentItem{}, err
	}
	return item, tx.Commit()
}

// ListAudiobookshelfContent returns the books of one row, or of all rows for
// an empty rowID.
func (s *Store) ListAudiobookshelfContent(rowID string) ([]AudiobookshelfContentItem, error) {
	rows, err := s.db.Query(`SELECT `+audiobookshelfContentColumns+` FROM audiobookshelf_content_items WHERE ?='' OR row_id=? ORDER BY row_id,sort_order`, rowID, rowID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []AudiobookshelfContentItem{}
	for rows.Next() {
		var v AudiobookshelfContentItem
		if err := rows.Scan(&v.ID, &v.RowID, &v.BookID, &v.LibraryID, &v.Title, &v.Author, &v.SortOrder, &v.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

// DeleteAudiobookshelfContent returns sql.ErrNoRows for an unknown id.
func (s *Store) DeleteAudiobookshelfContent(id string) error {
	result, err := s.db.Exec(`DELETE FROM audiobookshelf_content_items WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}
