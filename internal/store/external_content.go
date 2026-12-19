package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

type ExternalContentItem struct {
	ID               string `json:"id"`
	RowID            string `json:"row_id"`
	Provider         string `json:"provider"`
	MediaType        string `json:"media_type"`
	ProviderID       string `json:"provider_id"`
	ProviderURI      string `json:"provider_uri"`
	Source           string `json:"source,omitempty"`
	Name             string `json:"name"`
	Subtitle         string `json:"subtitle,omitempty"`
	SortOrder        int    `json:"sort_order"`
	CreatedAt        string `json:"created_at"`
	ArtworkURL       string `json:"artwork_url,omitempty"`
	ArtworkCachePath string `json:"artwork_cache_path,omitempty"`
}

func validExternalProvider(provider string) bool {
	switch provider {
	case "music-assistant", "jellyfin":
		return true
	default:
		return false
	}
}

func (s *Store) InsertExternalContentItem(item ExternalContentItem) (ExternalContentItem, error) {
	if !validID.MatchString(item.RowID) {
		return ExternalContentItem{}, fmt.Errorf("invalid row_id %q", item.RowID)
	}
	item.Provider = strings.TrimSpace(item.Provider)
	if !validExternalProvider(item.Provider) {
		return ExternalContentItem{}, fmt.Errorf("unsupported external provider %q", item.Provider)
	}
	item.MediaType = strings.TrimSpace(item.MediaType)
	item.ProviderID = strings.TrimSpace(item.ProviderID)
	item.ProviderURI = strings.TrimSpace(item.ProviderURI)
	item.Name = strings.TrimSpace(item.Name)
	if item.MediaType == "" || item.ProviderID == "" || item.ProviderURI == "" || item.Name == "" {
		return ExternalContentItem{}, errors.New("media_type, provider_id, provider_uri and name are required")
	}
	id, err := newUUIDv4()
	if err != nil {
		return ExternalContentItem{}, fmt.Errorf("generate external content id: %w", err)
	}
	item.ID = "external-" + id
	item.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	var maxOrder int
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(sort_order),0) FROM external_content_items WHERE row_id=?`, item.RowID).Scan(&maxOrder)
	item.SortOrder = maxOrder + 1
	_, err = s.db.Exec(`INSERT INTO external_content_items(
 id,row_id,provider,media_type,provider_id,provider_uri,source,name,subtitle,sort_order,created_at,artwork_url,artwork_cache_path)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		item.ID, item.RowID, item.Provider, item.MediaType, item.ProviderID, item.ProviderURI, strings.TrimSpace(item.Source),
		item.Name, item.Subtitle, item.SortOrder, item.CreatedAt, item.ArtworkURL, item.ArtworkCachePath)
	if err != nil {
		return ExternalContentItem{}, err
	}
	return item, nil
}

func (s *Store) ListExternalContentItems(rowID, provider string) ([]ExternalContentItem, error) {
	query := `SELECT id,row_id,provider,media_type,provider_id,provider_uri,source,name,subtitle,sort_order,created_at,artwork_url,artwork_cache_path
 FROM external_content_items WHERE row_id=?`
	args := []any{rowID}
	if strings.TrimSpace(provider) != "" {
		query += ` AND provider=?`
		args = append(args, strings.TrimSpace(provider))
	}
	query += ` ORDER BY sort_order`
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []ExternalContentItem{}
	for rows.Next() {
		var item ExternalContentItem
		if err := rows.Scan(
			&item.ID, &item.RowID, &item.Provider, &item.MediaType, &item.ProviderID, &item.ProviderURI, &item.Source,
			&item.Name, &item.Subtitle, &item.SortOrder, &item.CreatedAt, &item.ArtworkURL, &item.ArtworkCachePath,
		); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) ListAllExternalContentItems() ([]ExternalContentItem, error) {
	rows, err := s.db.Query(`SELECT id,row_id,provider,media_type,provider_id,provider_uri,source,name,subtitle,sort_order,created_at,artwork_url,artwork_cache_path
 FROM external_content_items ORDER BY row_id,sort_order`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []ExternalContentItem{}
	for rows.Next() {
		var item ExternalContentItem
		if err := rows.Scan(
			&item.ID, &item.RowID, &item.Provider, &item.MediaType, &item.ProviderID, &item.ProviderURI, &item.Source,
			&item.Name, &item.Subtitle, &item.SortOrder, &item.CreatedAt, &item.ArtworkURL, &item.ArtworkCachePath,
		); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) GetExternalContentItem(id string) (ExternalContentItem, bool, error) {
	var item ExternalContentItem
	err := s.db.QueryRow(`SELECT id,row_id,provider,media_type,provider_id,provider_uri,source,name,subtitle,sort_order,created_at,artwork_url,artwork_cache_path
 FROM external_content_items WHERE id=?`, id).Scan(
		&item.ID, &item.RowID, &item.Provider, &item.MediaType, &item.ProviderID, &item.ProviderURI, &item.Source,
		&item.Name, &item.Subtitle, &item.SortOrder, &item.CreatedAt, &item.ArtworkURL, &item.ArtworkCachePath,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ExternalContentItem{}, false, nil
		}
		return ExternalContentItem{}, false, err
	}
	return item, true, nil
}

// ErrExternalContentExists reports a title that the row already contains.
var ErrExternalContentExists = errors.New("this title is already in the row")

// ReassignExternalContentItem gives an existing tile another title. ID, row
// and position stay as they are.
func (s *Store) ReassignExternalContentItem(id string, title ExternalContentItem) (ExternalContentItem, error) {
	for _, field := range []*string{&title.MediaType, &title.ProviderID, &title.ProviderURI, &title.Source, &title.Name} {
		*field = strings.TrimSpace(*field)
	}
	if title.MediaType == "" || title.ProviderID == "" || title.ProviderURI == "" || title.Name == "" {
		return ExternalContentItem{}, errors.New("media_type, provider_id, provider_uri and name are required")
	}
	item, ok, err := s.GetExternalContentItem(id)
	if err != nil {
		return ExternalContentItem{}, err
	}
	if !ok {
		return ExternalContentItem{}, fmt.Errorf("external content item %q not found", id)
	}
	var taken int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM external_content_items WHERE row_id=? AND provider=? AND provider_uri=? AND id<>?`,
		item.RowID, item.Provider, title.ProviderURI, id).Scan(&taken); err != nil {
		return ExternalContentItem{}, err
	}
	if taken > 0 {
		return ExternalContentItem{}, ErrExternalContentExists
	}
	if _, err := s.db.Exec(`UPDATE external_content_items SET media_type=?,provider_id=?,provider_uri=?,source=?,name=?,subtitle=?,artwork_url=?,artwork_cache_path='' WHERE id=?`,
		title.MediaType, title.ProviderID, title.ProviderURI, title.Source, title.Name, title.Subtitle, title.ArtworkURL, id); err != nil {
		return ExternalContentItem{}, err
	}
	item, _, err = s.GetExternalContentItem(id)
	return item, err
}

func (s *Store) DeleteExternalContentItem(id string) error {
	_, err := s.db.Exec(`DELETE FROM external_content_items WHERE id=?`, id)
	return err
}

func (s *Store) UpdateExternalContentArtwork(id, artworkURL, cachePath string) error {
	result, err := s.db.Exec(`UPDATE external_content_items SET artwork_url=?,artwork_cache_path=? WHERE id=?`, artworkURL, cachePath, id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return fmt.Errorf("external content item %q not found", id)
	}
	return nil
}

func (s *Store) loadExternalProviderToken(provider string) (string, bool, error) {
	if !validExternalProvider(provider) {
		return "", false, fmt.Errorf("unsupported external provider %q", provider)
	}
	key := "provider." + provider + ".token"
	var value string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&value)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, nil
		}
		return "", false, err
	}
	return value, value != "", nil
}

func (s *Store) LoadExternalProviderToken(provider string) (string, bool, error) {
	return s.loadExternalProviderToken(provider)
}

func (s *Store) SaveExternalProviderToken(provider, value string) error {
	if !validExternalProvider(provider) {
		return fmt.Errorf("unsupported external provider %q", provider)
	}
	key := "provider." + provider + ".token"
	value = strings.TrimSpace(value)
	if value == "" {
		_, err := s.db.Exec(`DELETE FROM settings WHERE key=?`, key)
		return err
	}
	_, err := s.db.Exec(`INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
 ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`,
		key, value, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}
