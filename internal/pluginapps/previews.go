package pluginapps

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"time"
)

// Pictures from inside the apps lie at fixed places in the community
// repository. The index names only how many there are and what they contain;
// it never supplies an address.
const (
	previewIndexURL     = "https://raw.githubusercontent.com/splitti/MuPiBox-NG-Plugins/main/catalog/app-previews.json"
	previewRoot         = "https://raw.githubusercontent.com/splitti/MuPiBox-NG-Plugins/main/catalog/app-previews/"
	maxPreviewIndex     = 128 << 10
	maxPreviewBytes     = 1 << 20
	previewIndexTimeout = 8 * time.Second

	// MaxPreviews is the largest number of pictures the store shows per app.
	MaxPreviews = 8
)

var previewSumRE = regexp.MustCompile(`^[0-9a-f]{16}$`)

var errPreviewChanged = errors.New("app picture does not match the index")

// applyPreviews adds the pictures to the apps. Without a usable index the
// store simply shows the covers.
func (s *CatalogService) applyPreviews(ctx context.Context, catalog *Catalog) {
	for i := range catalog.Apps {
		catalog.Apps[i].Previews = nil // only the index sets them
	}
	ctx, cancel := context.WithTimeout(ctx, previewIndexTimeout)
	defer cancel()
	raw, err := getLimited(ctx, s.client(), previewIndexURL, maxPreviewIndex)
	if err != nil {
		return
	}
	var index struct {
		Schema int                        `json:"schema"`
		Apps   map[string]json.RawMessage `json:"apps"`
	}
	if json.Unmarshal(raw, &index) != nil || index.Schema != 1 {
		return
	}
	for i := range catalog.Apps {
		catalog.Apps[i].Previews = previewSums(index.Apps[catalog.Apps[i].ID])
	}
}

// previewSums reads the entry of one app; a damaged one costs only this app
// its pictures.
func previewSums(raw json.RawMessage) []string {
	var sums []string
	if len(raw) == 0 || json.Unmarshal(raw, &sums) != nil {
		return nil
	}
	if len(sums) > MaxPreviews {
		sums = sums[:MaxPreviews]
	}
	for _, sum := range sums {
		if !previewSumRE.MatchString(sum) {
			return nil
		}
	}
	return sums
}

// Preview loads picture number (from 1) of an app and compares it with the
// index, so that a picture is never kept under the name of another one.
func (s *CatalogService) Preview(ctx context.Context, e CatalogEntry, number int) ([]byte, error) {
	if !CheckID(e.ID) || number < 1 || number > len(e.Previews) {
		return nil, ErrNoIcon
	}
	data, err := getLimited(ctx, s.client(), previewRoot+e.ID+"-"+strconv.Itoa(number)+".webp", maxPreviewBytes)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:8]) != e.Previews[number-1] {
		return nil, errPreviewChanged
	}
	return data, nil
}
