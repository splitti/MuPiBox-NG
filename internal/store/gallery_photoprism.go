package store

// GalleryPhotoprism is the PhotoPrism whose albums the box shows. It has a
// setting of its own, so older versions keep it untouched.
type GalleryPhotoprism struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
	// CertSHA256 is the confirmed certificate of a server that has its own.
	CertSHA256 string   `json:"cert_sha256,omitempty"`
	Albums     []string `json:"albums"`
	// Password is an app password; it is never handed out again.
	Password string `json:"password"`
}

const galleryPhotoprismSetting = "gallery.photoprism"

// LoadGalleryPhotoprism returns the settings, empty if none were saved.
func (s *Store) LoadGalleryPhotoprism() (GalleryPhotoprism, error) {
	var v GalleryPhotoprism
	err := s.loadJSONSetting(galleryPhotoprismSetting, &v)
	if v.Albums == nil {
		v.Albums = []string{}
	}
	return v, err
}

// SaveGalleryPhotoprism stores them.
func (s *Store) SaveGalleryPhotoprism(v GalleryPhotoprism) error {
	return s.saveStructSetting(galleryPhotoprismSetting, v)
}
