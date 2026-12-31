package themepacks

import (
	"context"
	"errors"
)

const repositoryRoot = "https://raw.githubusercontent.com/splitti/MuPiBox-NG-Plugins/main/"
const maxPictureBytes = 1 << 20

// ErrNotFound means that the repository answered and has no such file.
var ErrNotFound = errors.New("theme catalog HTTP 404")

// ValidPicture reports whether id and view may become part of an address.
func ValidPicture(id, view string) bool {
	return len(id) <= 100 && themeID.MatchString(id) && !builtins[id] &&
		(view == "home" || view == "player" || view == "night")
}

// Picture loads a view of a catalog theme from the plugin repository. A theme
// without pictures of its own still has the small preview of its package.
func (s *CatalogService) Picture(ctx context.Context, id, view string) ([]byte, error) {
	if !ValidPicture(id, view) {
		return nil, ErrNotFound
	}
	data, err := s.download(ctx, repositoryRoot+"catalog/theme-previews/"+id+"-"+view+".webp", maxPictureBytes)
	if view == "player" && errors.Is(err, ErrNotFound) {
		return s.download(ctx, repositoryRoot+"themes/"+id+"/assets/preview.jpg", maxPictureBytes)
	}
	return data, err
}
