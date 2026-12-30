package store

// GallerySynology is the Synology Photos whose albums the box shows. Like the
// other photo servers it has a setting of its own, so older versions keep it
// untouched.
type GallerySynology struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
	Account string `json:"account"`
	// CertSHA256 is the confirmed certificate of a server that has its own.
	CertSHA256 string   `json:"cert_sha256,omitempty"`
	Albums     []string `json:"albums"`
	// Password is never handed out again.
	Password string `json:"password"`
}

// GalleryICloud lists shared iCloud albums with a public website.
type GalleryICloud struct {
	Enabled bool                 `json:"enabled"`
	Albums  []GalleryICloudAlbum `json:"albums"`
}

// GalleryICloudAlbum is one of them. Key is the end of its link; whoever has
// it can see the album, so it stays inside like a password.
type GalleryICloudAlbum struct {
	Key   string `json:"key"`
	Title string `json:"title"`
}

const (
	gallerySynologySetting = "gallery.synology"
	galleryICloudSetting   = "gallery.icloud"
	galleryOfflineSetting  = "gallery.offline"
)

// LoadGallerySynology returns the settings, empty if none were saved.
func (s *Store) LoadGallerySynology() (GallerySynology, error) {
	var v GallerySynology
	err := s.loadJSONSetting(gallerySynologySetting, &v)
	if v.Albums == nil {
		v.Albums = []string{}
	}
	return v, err
}

// SaveGallerySynology stores them.
func (s *Store) SaveGallerySynology(v GallerySynology) error {
	return s.saveStructSetting(gallerySynologySetting, v)
}

// LoadGalleryICloud returns the shared albums, none if nothing was saved.
func (s *Store) LoadGalleryICloud() (GalleryICloud, error) {
	var v GalleryICloud
	err := s.loadJSONSetting(galleryICloudSetting, &v)
	return v, err
}

// SaveGalleryICloud stores them.
func (s *Store) SaveGalleryICloud(v GalleryICloud) error {
	return s.saveStructSetting(galleryICloudSetting, v)
}

// GalleryOffline says how many megabytes of the online albums are kept on the
// box, 0 for none.
type GalleryOffline struct {
	MB int `json:"mb"`
}

// LoadGalleryOffline returns the choice, none if nothing was saved.
func (s *Store) LoadGalleryOffline() (GalleryOffline, error) {
	var v GalleryOffline
	err := s.loadJSONSetting(galleryOfflineSetting, &v)
	return v, err
}

// SaveGalleryOffline stores it.
func (s *Store) SaveGalleryOffline(v GalleryOffline) error {
	return s.saveStructSetting(galleryOfflineSetting, v)
}
