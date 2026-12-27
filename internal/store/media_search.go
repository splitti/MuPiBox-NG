package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
)

// Which provider catalogues the media search may ask, per child profile. The
// empty profile ID stands for the box without an active profile. Each profile
// has a key of its own: an older version that rewrites the profiles leaves
// these keys alone, and a missing key means "own collection only".
const mediaSearchCatalogPrefix = "media_search.catalogs:"

func mediaSearchCatalogKey(profile string) (string, error) {
	if profile == "" {
		return mediaSearchCatalogPrefix + "box", nil
	}
	if profile == "box" || !ValidParentalProfileID(profile) {
		return "", errors.New("invalid profile")
	}
	return mediaSearchCatalogPrefix + profile, nil
}

func (s *Store) LoadMediaSearchCatalogs(profile string) ([]string, error) {
	key, err := mediaSearchCatalogKey(profile)
	if err != nil {
		return nil, err
	}
	var raw string
	err = s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []string{}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) SaveMediaSearchCatalogs(profile string, catalogs []string) error {
	key, err := mediaSearchCatalogKey(profile)
	if err != nil {
		return err
	}
	if len(catalogs) > 64 {
		return errors.New("too many catalogues")
	}
	clean := append([]string{}, catalogs...)
	slices.Sort(clean)
	return s.saveStructSetting(key, slices.Compact(clean))
}
