package store

// CoverSearch is off until parents allow sending folder names to the services.
type CoverSearch struct {
	Enabled  bool `json:"enabled"`
	SaveFile bool `json:"save_file"` // also write cover.jpg into local album folders
}

// CoverResult remembers what the search did with one album folder.
type CoverResult struct {
	State string `json:"state"`          // "found", "none", "rejected", "failed"
	File  string `json:"file,omitempty"` // checksum of the cover.jpg the search wrote
	At    int64  `json:"at"`
}

const (
	coverSearchSetting  = "cover.search"
	coverResultsSetting = "cover.results"
)

func (s *Store) CoverSearch() (CoverSearch, error) {
	var out CoverSearch
	err := s.loadJSONSetting(coverSearchSetting, &out)
	return out, err
}

func (s *Store) SaveCoverSearch(v CoverSearch) error {
	return s.saveStructSetting(coverSearchSetting, v)
}

func (s *Store) CoverResults() (map[string]CoverResult, error) {
	out := map[string]CoverResult{}
	err := s.loadJSONSetting(coverResultsSetting, &out)
	return out, err
}

func (s *Store) SaveCoverResults(v map[string]CoverResult) error {
	return s.saveStructSetting(coverResultsSetting, v)
}
