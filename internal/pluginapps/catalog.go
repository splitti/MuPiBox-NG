package pluginapps

// Curated catalog client. Catalog data is NOT executable authority:
// official repository and release origin are fixed, and package checksums,
// manifests and explicitly approved permissions must all match before install.

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	CatalogURL             = "https://raw.githubusercontent.com/splitti/MuPiBox-NG-Plugins/main/catalog/apps.json"
	CapabilityCatalogURL   = "https://raw.githubusercontent.com/splitti/MuPiBox-NG-Plugins/main/catalog/capability-apps.json"
	ExtendedCatalogURL     = "https://raw.githubusercontent.com/splitti/MuPiBox-NG-Plugins/main/catalog/first-party-apps.json"
	CatalogDatesURL        = "https://raw.githubusercontent.com/splitti/MuPiBox-NG-Plugins/main/catalog/app-dates.json"
	officialReleaseRoot    = "https://github.com/splitti/MuPiBox-NG-Plugins/releases/download/"
	maxCatalogBytes        = 256 << 10
	catalogRequestTimeout  = 25 * time.Second
	packageDownloadTimeout = 10 * time.Minute
)

var releaseTagRE = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(?:-(?:preview|alpha|beta|rc)\.[0-9]+)?$`)
var releaseAssetRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*\.mupiapp$`)
var digestRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Icons are passive images in our public, fixed community repository only.
var catalogIconRE = regexp.MustCompile(`^examples/[A-Za-z0-9_-]+/(?:[A-Za-z0-9_-]+/){0,3}[A-Za-z0-9_.-]+\.(?:png|jpg|jpeg|webp)$`)

type CatalogEntry struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	Icon          string `json:"icon,omitempty"`
	PublishedAt   string `json:"publishedAt,omitempty"`
	UpdatedAt     string `json:"updatedAt,omitempty"`
	Category      string `json:"category"`
	StoreCategory string `json:"storeCategory,omitempty"`
	// StoreCategories are the store groups, the main one first.
	StoreCategories []string `json:"storeCategories,omitempty"`
	Author          string   `json:"author"`
	Version         string   `json:"version"`
	ReleaseTag      string   `json:"releaseTag"`
	Asset           string   `json:"asset"`
	SHA256          string   `json:"sha256"`
	Permissions     []string `json:"permissions"`
	// MinNG is the oldest MuPiBox NG release the app runs on.
	MinNG string `json:"minNg,omitempty"`
	// Incompatible is set by the box, never by the catalog.
	Incompatible bool `json:"incompatible,omitempty"`
	// Previews are the checksums of the pictures from inside the app. The
	// box takes them from their own index, never from the catalog.
	Previews       []string `json:"previews,omitempty"`
	notesSignature string
}

type Catalog struct {
	Schema int            `json:"schema"`
	Apps   []CatalogEntry `json:"apps"`
}

type CatalogService struct {
	Client                 *http.Client
	downloadTimeout        time.Duration
	AllowNotes             func() bool
	AllowExtended          bool
	AllowCapabilityCatalog bool
	// AllowStoreFeed reads the catalog for boxes from 1.2.0 on first.
	AllowStoreFeed bool
	HostVersion    string

	cacheMu  sync.Mutex
	cached   Catalog
	cachedAt time.Time
}

// Cached returns a catalog that is at most maxAge old. Opening the store,
// reviewing an app and installing it otherwise load the same files each time.
func (s *CatalogService) Cached(ctx context.Context, maxAge time.Duration) (Catalog, error) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if !s.cachedAt.IsZero() && time.Since(s.cachedAt) < maxAge {
		return s.cached.clone(), nil
	}
	catalog, err := s.Fetch(ctx)
	if err != nil {
		return Catalog{}, err
	}
	s.applyPreviews(ctx, &catalog)
	s.cached, s.cachedAt = catalog, time.Now()
	return catalog.clone(), nil
}

// Forget makes the next request load the catalog again.
func (s *CatalogService) Forget() {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	s.cachedAt = time.Time{}
}

func (c Catalog) clone() Catalog {
	c.Apps = slices.Clone(c.Apps)
	return c
}

// HTTPS only, no arbitrary redirect targets. GitHub release assets are
// redirected to a second, explicitly pinned githubusercontent origin.
func allowedCatalogOrigin(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	switch u.Hostname() {
	case "raw.githubusercontent.com", "github.com", "release-assets.githubusercontent.com":
		return true
	default:
		return false
	}
}

func NewCatalogService() *CatalogService {
	client := &http.Client{
		Timeout: catalogRequestTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || !allowedCatalogOrigin(req.URL) {
				return errors.New("unexpected catalog download redirect")
			}
			return nil
		},
	}
	return &CatalogService{Client: client, downloadTimeout: packageDownloadTimeout, AllowExtended: true, AllowCapabilityCatalog: true, AllowStoreFeed: true}
}
func (s *CatalogService) client() *http.Client {
	if s != nil && s.Client != nil {
		return s.Client
	}
	return NewCatalogService().Client
}

// Large packages must not share the short metadata request deadline.
// Copy the client to retain the pinned redirect policy and shared transport
// without mutating the client used by concurrent catalog lookups.
func (s *CatalogService) downloadClient() *http.Client {
	client := *s.client()
	if s == nil || s.Client == nil {
		client.Timeout = packageDownloadTimeout
	} else if s.downloadTimeout > 0 {
		client.Timeout = s.downloadTimeout
	}
	return &client
}

func getLimited(ctx context.Context, client *http.Client, rawURL string, maximum int64) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil || !allowedCatalogOrigin(u) {
		return nil, errors.New("disallowed catalog URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "MuPiBox-NG-Plugin-Catalog/1")
	req.Header.Set("Accept", "application/octet-stream, application/json;q=0.9")
	response, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("catalog download HTTP %d", response.StatusCode)
	}
	if response.ContentLength > maximum {
		return nil, errors.New("catalog download exceeds size limit")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maximum+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maximum {
		return nil, errors.New("catalog download exceeds size limit")
	}
	return data, nil
}

func ValidateCatalog(c Catalog) error {
	if c.Schema != 1 || len(c.Apps) == 0 || len(c.Apps) > 64 {
		return errors.New("unsupported or empty plugin catalog")
	}
	seen := map[string]bool{}
	for _, e := range c.Apps {
		if !CheckID(e.ID) || seen[e.ID] {
			return errors.New("invalid or duplicate catalog app ID")
		}
		seen[e.ID] = true
		if !semver.MatchString(e.Version) || !releaseTagRE.MatchString(e.ReleaseTag) ||
			!releaseAssetRE.MatchString(e.Asset) || !digestRE.MatchString(e.SHA256) {
			return fmt.Errorf("invalid catalog version, artifact or digest for %q", e.ID)
		}
		if strings.TrimSpace(e.Name) == "" || len(e.Name) > 100 || len(e.Author) > 100 || len(e.Description) > 1000 {
			return errors.New("invalid catalog metadata")
		}
		if e.Icon != "" && (len(e.Icon) > 180 || !catalogIconRE.MatchString(e.Icon)) {
			return fmt.Errorf("invalid catalog icon for %q", e.ID)
		}
		// Match the official community catalog contract, which includes
		// utility and miscellaneous apps (e.g. Funny MuPi). Reject unknown
		// values with the offending ID so one bad entry is diagnosable.
		switch e.Category {
		case "games", "learning", "creative", "tools", "other":
		default:
			return fmt.Errorf("invalid catalog category %q for %q", e.Category, e.ID)
		}
		if e.StoreCategory != "" && !ValidStoreCategory(e.StoreCategory) {
			return fmt.Errorf("invalid store category %q for %q", e.StoreCategory, e.ID)
		}
		if err := ValidatePermissions(e.Permissions); err != nil {
			return fmt.Errorf("invalid catalog permissions for %q: %w", e.ID, err)
		}
	}
	return nil
}

func (s *CatalogService) Fetch(ctx context.Context) (Catalog, error) {
	if s.AllowStoreFeed {
		catalog, err := s.storeFeed(ctx)
		if err == nil {
			s.appendNotes(ctx, &catalog)
			return catalog, nil
		}
		if ctx.Err() != nil {
			return Catalog{}, err
		}
		log.Printf("CommunityApps: using the older catalogs: %v", err)
	}
	body, err := getLimited(ctx, s.client(), CatalogURL, maxCatalogBytes)
	if err != nil {
		return Catalog{}, err
	}
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.DisallowUnknownFields()
	var catalog Catalog
	if err := decoder.Decode(&catalog); err != nil {
		return Catalog{}, err
	}
	if err := ValidateCatalog(catalog); err != nil {
		return Catalog{}, err
	}
	s.appendExtended(ctx, &catalog)
	s.appendCapabilityCatalog(ctx, &catalog)
	s.appendNotes(ctx, &catalog)
	s.applyListingMetadata(ctx, &catalog)
	return catalog, nil
}

// applyListingMetadata adds display-only data from a separate, fixed file, for
// every feed. Keeping it outside apps.json preserves older NG clients with
// strict decoders. An unavailable file must never break app installations.
func (s *CatalogService) applyListingMetadata(ctx context.Context, catalog *Catalog) {
	for i := range catalog.Apps {
		catalog.Apps[i].StoreCategories = nil // only the metadata file sets them
	}
	raw, err := getLimited(ctx, s.client(), CatalogDatesURL, 64<<10)
	if err != nil {
		return
	}
	var metadata struct {
		Schema int `json:"schema"`
		Apps   map[string]struct {
			PublishedAt     string   `json:"publishedAt"`
			UpdatedAt       string   `json:"updatedAt"`
			StoreCategory   string   `json:"storeCategory"`
			StoreCategories []string `json:"storeCategories"`
		} `json:"apps"`
	}
	if json.Unmarshal(raw, &metadata) != nil || metadata.Schema != 1 {
		return
	}
	for i := range catalog.Apps {
		item, ok := metadata.Apps[catalog.Apps[i].ID]
		if !ok {
			continue
		}
		if validCatalogDate(item.PublishedAt) {
			catalog.Apps[i].PublishedAt = item.PublishedAt
		}
		if validCatalogDate(item.UpdatedAt) {
			catalog.Apps[i].UpdatedAt = item.UpdatedAt
		}
		// Releases before 1.1.2 reject an unknown field in apps.json but
		// ignore it in this file.
		if catalog.Apps[i].StoreCategory == "" && ValidStoreCategory(item.StoreCategory) {
			catalog.Apps[i].StoreCategory = item.StoreCategory
		}
		catalog.Apps[i].StoreCategories = listingCategories(item.StoreCategories)
	}
}

func validCatalogDate(value string) bool {
	if len(value) != len("2006-01-02T15:04:05Z") || !strings.HasSuffix(value, "Z") {
		return false
	}
	parsed, err := time.Parse("2006-01-02T15:04:05Z", value)
	return err == nil && !parsed.IsZero()
}

func SamePermissions(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x := append([]string{}, a...)
	y := append([]string{}, b...)
	sort.Strings(x)
	sort.Strings(y)
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}

// ErrIncompatible: the catalog asks for a newer MuPiBox NG.
var ErrIncompatible = errors.New("the app needs a newer MuPiBox NG release")

func (s *CatalogService) Download(ctx context.Context, e CatalogEntry) ([]byte, error) {
	if e.Incompatible {
		return nil, ErrIncompatible
	}
	if err := ValidateCatalog(Catalog{Schema: 1, Apps: []CatalogEntry{e}}); err != nil {
		return nil, err
	}
	target := officialReleaseRoot + url.PathEscape(e.ReleaseTag) + "/" + url.PathEscape(e.Asset)
	body, err := getLimited(ctx, s.downloadClient(), target, MaxArchiveBytes)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(body)
	expected, _ := hex.DecodeString(e.SHA256)
	if subtle.ConstantTimeCompare(digest[:], expected) != 1 {
		return nil, errors.New("catalog package SHA-256 mismatch")
	}
	_, err = InspectCatalog(body, e)
	if err != nil {
		return nil, fmt.Errorf("invalid catalog package: %w", err)
	}
	return body, nil
}

// CompareVersions returns -1/0/+1 for semver-like v1 app versions.
// Stable versions sort after prerelease versions.
func CompareVersions(a, b string) int {
	pa := strings.SplitN(a, "-", 2)
	pb := strings.SplitN(b, "-", 2)
	na := strings.Split(pa[0], ".")
	nb := strings.Split(pb[0], ".")
	if len(na) != 3 || len(nb) != 3 {
		return strings.Compare(a, b)
	}
	for i := 0; i < 3; i++ {
		ai, ea := strconv.ParseUint(na[i], 10, 64)
		bi, eb := strconv.ParseUint(nb[i], 10, 64)
		if ea != nil || eb != nil {
			return strings.Compare(a, b)
		}
		if ai < bi {
			return -1
		}
		if ai > bi {
			return 1
		}
	}
	if len(pa) == 1 && len(pb) == 2 {
		return 1
	}
	if len(pa) == 2 && len(pb) == 1 {
		return -1
	}
	if len(pa) == 1 {
		return 0
	}
	va := strings.Split(pa[1], ".")
	vb := strings.Split(pb[1], ".")
	for i := 0; i < len(va) && i < len(vb); i++ {
		if va[i] == vb[i] {
			continue
		}
		ai, ea := strconv.ParseUint(va[i], 10, 64)
		bi, eb := strconv.ParseUint(vb[i], 10, 64)
		if ea == nil && eb == nil {
			if ai < bi {
				return -1
			}
			if ai > bi {
				return 1
			}
			continue
		}
		if ea == nil {
			return -1
		}
		if eb == nil {
			return 1
		}
		return strings.Compare(va[i], vb[i])
	}
	if len(va) < len(vb) {
		return -1
	}
	if len(va) > len(vb) {
		return 1
	}
	return 0
}

func (c Catalog) Find(id string) (CatalogEntry, bool) {
	for _, e := range c.Apps {
		if e.ID == id {
			return e, true
		}
	}
	return CatalogEntry{}, false
}

const maxIconBytes = 4 << 20

// ErrNoIcon means that the catalog names no picture for an app.
var ErrNoIcon = errors.New("app has no catalog picture")

// Icon loads the picture an app has in the catalog. Its path was checked with
// the catalog; it always lies in the examples of the plugin repository.
func (s *CatalogService) Icon(ctx context.Context, e CatalogEntry) ([]byte, error) {
	if !catalogIconRE.MatchString(e.Icon) || strings.Contains(e.Icon, "..") {
		return nil, ErrNoIcon
	}
	return getLimited(ctx, s.client(), "https://raw.githubusercontent.com/splitti/MuPiBox-NG-Plugins/main/"+e.Icon, maxIconBytes)
}
