package classicmigration

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"mupibox/internal/store"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
)

type classicTag struct {
	UID   string         `json:"uid"`
	Media map[string]any `json:"media"`
}

var tagUID = regexp.MustCompile("^[0-9A-Fa-f]{8,20}$")
var audibleID = regexp.MustCompile("^[A-Z0-9]{10}$")

const nfcRoot = "home/dietpi/.mupibox/data/extensions/data/nfc/"

func (p *Plan) readTags(entries map[string]*zip.File) {
	f := entries[nfcRoot+"tag-assignments.json"]
	if f == nil {
		f = entries[nfcRoot+"tags.json"]
	}
	if f == nil {
		return
	}
	var raw struct {
		Tags json.RawMessage `json:"tags"`
		Flex string          `json:"flex"`
	}
	if readJSON(f, &raw) != nil {
		p.Report.Skipped["rfid_invalid_file"]++
		return
	}
	var list []classicTag
	if json.Unmarshal(raw.Tags, &list) != nil {
		var m map[string]classicTag
		if json.Unmarshal(raw.Tags, &m) != nil {
			p.Report.Skipped["rfid_invalid_file"]++
			return
		}
		for uid, t := range m {
			t.UID = uid
			list = append(list, t)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].UID < list[j].UID })
	seen := map[string]bool{}
	for _, t := range list {
		t.UID = strings.ToUpper(t.UID)
		if !tagUID.MatchString(t.UID) || seen[t.UID] || strings.EqualFold(t.UID, raw.Flex) || val(t.Media, "browse") != "" {
			p.Report.Skipped["rfid_unsupported"]++
			continue
		}
		seen[t.UID] = true
		switch val(t.Media, "type") {
		case "spotify":
			if (spotifyID.MatchString(val(t.Media, "id")) && val(t.Media, "playlistid") == "" && val(t.Media, "showid") == "" && val(t.Media, "audiobookid") == "") || (spotifyID.MatchString(val(t.Media, "playlistid")) && val(t.Media, "id") == "" && val(t.Media, "showid") == "" && val(t.Media, "audiobookid") == "") {
				p.tags = append(p.tags, t)
				continue
			}
		case "radio":
			radios := p.radios
			if p.family != nil {
				radios = p.family.radios
			}
			if slices.ContainsFunc(radios, func(r store.RadioStation) bool { return r.StreamURL == val(t.Media, "id") }) {
				p.tags = append(p.tags, t)
				continue
			}
		case "audible":
			if val(t.Media, "audibleKind") == "book" && audibleID.MatchString(val(t.Media, "id")) {
				p.tags = append(p.tags, t)
				continue
			}
		case "library":
			folder := val(t.Media, "libraryPath")
			if safePath(folder) {
				for _, m := range p.Media {
					if path.Dir(m.Relative) == folder && isAudio(m.Relative) {
						p.tags = append(p.tags, t)
						goto next
					}
				}
			}
		}
		p.Report.Skipped["rfid_unsupported"]++
	next:
	}
	p.Report.Manual = append(p.Report.Manual, "NFC reader hardware must be configured again; collection/flex tags are not converted")
	delete(p.Report.Skipped, "rfid_files")
	p.Report.RFIDBindings = len(p.tags)
}
func isAudio(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".mp3", ".flac", ".wav", ".wma", ".ogg", ".opus", ".m4a", ".aac":
		return true
	}
	return false
}
func localID(name string) string { h := sha256.Sum256([]byte(name)); return hex.EncodeToString(h[:16]) }
func (p Plan) applyTags(s *store.Store) error {
	for _, t := range p.tags {
		typ, id := "", ""
		switch val(t.Media, "type") {
		case "spotify":
			typ, id = "spotify-album", val(t.Media, "id")
			if v := val(t.Media, "playlistid"); v != "" {
				typ, id = "spotify-playlist", v
			}
		case "radio":
			stations, err := s.ListAllRadioStations()
			if err != nil {
				return err
			}
			for _, r := range stations {
				if r.StreamURL == val(t.Media, "id") {
					typ, id = "radio-station", r.ID
					break
				}
			}
		case "audible":
			typ, id = "audible-book", val(t.Media, "id")
		case "library":
			typ, id = "local-folder", localID(val(t.Media, "libraryPath"))
		}
		if _, err := s.CreateRFIDBinding("", t.UID, typ, id); err != nil {
			return err
		}
	}
	return nil
}
