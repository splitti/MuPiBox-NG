package audiobookshelf

// Streaming and listening progress. Unlike the offline import these never
// read a whole file into the box, so the import size limits do not apply.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"
)

var (
	ErrUnauthorized = errors.New("Audiobookshelf rejected the access token")
	ErrNotFound     = errors.New("not found on the Audiobookshelf server")
	ErrUnreachable  = errors.New("Audiobookshelf request failed")
)

func statusError(code int) error {
	switch code {
	case http.StatusUnauthorized:
		return ErrUnauthorized
	case http.StatusNotFound:
		return ErrNotFound
	}
	return fmt.Errorf("Audiobookshelf returned HTTP %d", code)
}

// Part is one audio file of a book, in playing order.
type Part struct {
	Ino      string
	Duration float64 // seconds
}

type BookDetail struct {
	Book
	LibraryID string
	Parts     []Part
}

// Duration of the whole book; the server counts progress over all files.
func (b BookDetail) Duration() float64 {
	total := 0.0
	for _, p := range b.Parts {
		total += p.Duration
	}
	return total
}

// Locate turns a position in the book into a file and a position in it.
func (b BookDetail) Locate(position float64) (int, float64) {
	if !(position > 0) {
		return 0, 0
	}
	for i, p := range b.Parts {
		if position < p.Duration {
			return i, position
		}
		position -= p.Duration
	}
	return 0, 0 // past the end: from the start again
}

// Offset is the reverse of Locate.
func (b BookDetail) Offset(part int, position float64) float64 {
	for i := 0; i < part && i < len(b.Parts); i++ {
		position += b.Parts[i].Duration
	}
	return position
}

func (c *Client) Detail(ctx context.Context, bookID string) (BookDetail, error) {
	if !ValidID(bookID) {
		return BookDetail{}, errors.New("invalid audiobook identifier")
	}
	var book item
	// A book of many files has a long description of each.
	if err := c.jsonUpTo(ctx, 4*MaxJSON, "/api/items/"+bookID, map[string][]string{"expanded": {"1"}}, &book); err != nil {
		return BookDetail{}, err
	}
	if book.ID != bookID || !ValidID(book.LibraryID) || book.MediaType != "book" || book.Missing || book.Invalid || len(book.Media.AudioFiles) > 2000 {
		return BookDetail{}, errors.New("book is not available")
	}
	title, author := book.Media.Metadata.Title, book.Media.Metadata.Author
	if len(title) > 512 || len(author) > 512 {
		return BookDetail{}, errors.New("book title too long")
	}
	out := BookDetail{Book: Book{ID: bookID, Title: title, Author: author}, LibraryID: book.LibraryID}
	files := book.Media.AudioFiles
	sort.SliceStable(files, func(i, j int) bool { return files[i].Index < files[j].Index })
	seen := map[string]bool{}
	for _, f := range files {
		if f.Exclude {
			continue
		}
		// Without every duration the position in the book cannot be known.
		if !ValidID(f.Ino) || seen[f.Ino] || !allowedExtension(strings.ToLower(f.Metadata.Ext)) || !(f.Duration > 0) || f.Duration > 1e7 || math.IsInf(f.Duration, 0) {
			return BookDetail{}, errors.New("this book has audio files the box cannot play")
		}
		seen[f.Ino] = true
		out.Parts = append(out.Parts, Part{Ino: f.Ino, Duration: f.Duration})
	}
	if len(out.Parts) == 0 {
		return BookDetail{}, errors.New("book has no audio files")
	}
	return out, nil
}

// Stream opens one audio file. rangeHeader is passed on so the player can seek;
// the request lives as long as ctx.
func (c *Client) Stream(ctx context.Context, bookID, ino, rangeHeader string) (*http.Response, error) {
	if !ValidID(bookID) || !ValidID(ino) || len(rangeHeader) > 128 {
		return nil, errors.New("invalid audio request")
	}
	u := *c.base
	u.Path = "/api/items/" + bookID + "/file/" + ino
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, errors.New("invalid provider request")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept-Encoding", "identity")
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	r, err := c.http.Do(req)
	if err != nil {
		return nil, ErrUnreachable
	}
	if r.StatusCode != http.StatusOK && r.StatusCode != http.StatusPartialContent && r.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		r.Body.Close()
		return nil, statusError(r.StatusCode)
	}
	return r, nil
}

// Progress is the server's listening position in the whole book.
type Progress struct {
	CurrentTime float64 `json:"currentTime"`
	Duration    float64 `json:"duration"`
	Finished    bool    `json:"isFinished"`
	LastUpdate  int64   `json:"lastUpdate"` // Unix milliseconds
}

// Progress returns false when the server has none for this book.
func (c *Client) Progress(ctx context.Context, bookID string) (Progress, bool, error) {
	var out Progress
	if !ValidID(bookID) {
		return out, false, errors.New("invalid audiobook identifier")
	}
	err := c.json(ctx, "/api/me/progress/"+bookID, nil, &out)
	if errors.Is(err, ErrNotFound) {
		return Progress{}, false, nil
	}
	return out, err == nil, err
}

func (c *Client) SaveProgress(ctx context.Context, bookID string, p Progress) error {
	if !ValidID(bookID) || !(p.CurrentTime >= 0) || !(p.Duration > 0) {
		return errors.New("invalid progress")
	}
	raw, err := json.Marshal(map[string]any{"currentTime": p.CurrentTime, "duration": p.Duration,
		"progress": math.Min(1, p.CurrentTime/p.Duration), "isFinished": p.Finished, "lastUpdate": p.LastUpdate})
	if err != nil {
		return err
	}
	u := *c.base
	u.Path = "/api/me/progress/" + bookID
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, u.String(), bytes.NewReader(raw))
	if err != nil {
		return errors.New("invalid provider request")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	r, err := c.http.Do(req)
	if err != nil {
		return ErrUnreachable
	}
	defer r.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 64<<10))
	if r.StatusCode != http.StatusOK {
		return statusError(r.StatusCode)
	}
	return nil
}
