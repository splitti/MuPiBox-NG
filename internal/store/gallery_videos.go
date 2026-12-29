package store

// GalleryVideos says whether the photo gallery may show videos. It has a
// setting of its own, so older versions keep it untouched.
type GalleryVideos struct {
	Enabled bool `json:"enabled"`
}

const galleryVideosSetting = "gallery.videos"

// LoadGalleryVideos is off unless a parent switched it on.
func (s *Store) LoadGalleryVideos() (GalleryVideos, error) {
	var v GalleryVideos
	err := s.loadJSONSetting(galleryVideosSetting, &v)
	return v, err
}

// SaveGalleryVideos stores the switch.
func (s *Store) SaveGalleryVideos(v GalleryVideos) error {
	return s.saveStructSetting(galleryVideosSetting, v)
}
