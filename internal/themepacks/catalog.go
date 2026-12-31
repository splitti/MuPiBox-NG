package themepacks

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const CatalogURL = "https://raw.githubusercontent.com/splitti/MuPiBox-NG-Plugins/main/catalog/themes.json"
const githubReleaseRoot = "https://github.com/splitti/MuPiBox-NG-Plugins/releases/download/"

var releaseTag = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(?:-(?:preview|alpha|beta|rc)\.[0-9]+)?$`)
var assetName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*\.mupitheme$`)
var digest = regexp.MustCompile(`^[a-f0-9]{64}$`)

type CatalogEntry struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Author      string `json:"author"`
	Version     string `json:"version"`
	ReleaseTag  string `json:"releaseTag"`
	Asset       string `json:"asset"`
	SHA256      string `json:"sha256"`
}
type Catalog struct {
	Schema int            `json:"schema"`
	Themes []CatalogEntry `json:"themes"`
}
type CatalogService struct{ Client *http.Client }

func officialOrigin(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	switch u.Hostname() {
	case "raw.githubusercontent.com", "github.com", "release-assets.githubusercontent.com":
		return true
	}
	return false
}
func NewCatalogService() *CatalogService {
	return &CatalogService{Client: &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !officialOrigin(r.URL) {
			return errors.New("theme catalog redirect denied")
		}
		return nil
	}}}
}
func (s *CatalogService) client() *http.Client {
	if s != nil && s.Client != nil {
		return s.Client
	}
	return NewCatalogService().Client
}
func (s *CatalogService) download(ctx context.Context, raw string, max int64) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil || !officialOrigin(u) {
		return nil, errors.New("theme catalog URL denied")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "MuPiBox-NG-Themes/1")
	resp, err := s.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("theme catalog HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > max {
		return nil, errors.New("theme catalog exceeds limit")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > max {
		return nil, errors.New("theme catalog exceeds limit")
	}
	return body, nil
}
func ValidateCatalog(c Catalog) error {
	if c.Schema != 1 || len(c.Themes) > 64 {
		return errors.New("unsupported theme catalog")
	}
	seen := map[string]bool{}
	for _, e := range c.Themes {
		if len(e.ID) > 100 || !themeID.MatchString(e.ID) || builtins[e.ID] || seen[e.ID] {
			return errors.New("invalid catalog theme ID")
		}
		seen[e.ID] = true
		if !versionPattern.MatchString(e.Version) || !releaseTag.MatchString(e.ReleaseTag) || !assetName.MatchString(e.Asset) || !digest.MatchString(e.SHA256) {
			return fmt.Errorf("invalid catalog artifact or version for %s", e.ID)
		}
		if len(e.Name) == 0 || len(e.Name) > 100 || len(e.Author) > 100 || len(e.Description) > 500 {
			return errors.New("invalid theme catalog metadata")
		}
	}
	return nil
}
func (s *CatalogService) Fetch(ctx context.Context) (Catalog, error) {
	body, err := s.download(ctx, CatalogURL, 256<<10)
	if err != nil {
		return Catalog{}, err
	}
	var c Catalog
	if err := decodeStrict(body, &c); err != nil {
		return Catalog{}, err
	}
	return c, ValidateCatalog(c)
}
func (c Catalog) Find(id string) (CatalogEntry, bool) {
	for _, e := range c.Themes {
		if e.ID == id {
			return e, true
		}
	}
	return CatalogEntry{}, false
}
func (s *CatalogService) Download(ctx context.Context, e CatalogEntry) ([]byte, error) {
	if err := ValidateCatalog(Catalog{Schema: 1, Themes: []CatalogEntry{e}}); err != nil {
		return nil, err
	}
	u := githubReleaseRoot + url.PathEscape(e.ReleaseTag) + "/" + url.PathEscape(e.Asset)
	blob, err := s.download(ctx, u, MaxArchiveBytes)
	if err != nil {
		return nil, err
	}
	actual := sha256.Sum256(blob)
	expected, _ := hex.DecodeString(e.SHA256)
	if subtle.ConstantTimeCompare(actual[:], expected) != 1 {
		return nil, errors.New("theme catalog SHA-256 mismatch")
	}
	p, err := Inspect(blob)
	if err != nil {
		return nil, err
	}
	if p.ID != e.ID || p.Version != e.Version || p.Name != e.Name || strings.TrimSpace(p.Author) != strings.TrimSpace(e.Author) {
		return nil, errors.New("theme catalog metadata does not match package")
	}
	return blob, nil
}

// CompareVersions orders validated v1 semantic versions (prerelease before stable).
func CompareVersions(a, b string) int {
	split := func(v string) ([]int, string) {
		chunks := strings.SplitN(v, "-", 2)
		nums := strings.Split(chunks[0], ".")
		values := make([]int, 3)
		for i := 0; i < 3 && i < len(nums); i++ {
			values[i], _ = strconv.Atoi(nums[i])
		}
		if len(chunks) == 2 {
			return values, chunks[1]
		}
		return values, ""
	}
	aa, ap := split(a)
	bb, bp := split(b)
	for i := 0; i < 3; i++ {
		if aa[i] > bb[i] {
			return 1
		}
		if aa[i] < bb[i] {
			return -1
		}
	}
	if ap == bp {
		return 0
	}
	if ap == "" {
		return 1
	}
	if bp == "" {
		return -1
	}
	if ap > bp {
		return 1
	}
	return -1
}
