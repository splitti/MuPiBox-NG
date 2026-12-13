package store

import (
	"fmt"
	"regexp"
)

var localAlbumID = regexp.MustCompile("^[a-f0-9]{32}$")

// LocalAlbumList preserves direct playback for existing configurations.
func (v PlayerSettings) LocalAlbumList(id string) bool {
	if mode, ok := v.LocalAlbumTapOverrides[id]; ok {
		return mode == "list"
	}
	return v.LocalAlbumTapMode == "list"
}

func validateLocalAlbumTap(v PlayerSettings) error {
	if v.LocalAlbumTapMode != "" && v.LocalAlbumTapMode != "direct" && v.LocalAlbumTapMode != "list" {
		return fmt.Errorf("invalid local album tap mode")
	}
	if len(v.LocalAlbumTapOverrides) > 1000 {
		return fmt.Errorf("too many local album tap overrides")
	}
	for id, mode := range v.LocalAlbumTapOverrides {
		if !localAlbumID.MatchString(id) || (mode != "direct" && mode != "list") {
			return fmt.Errorf("invalid local album tap override")
		}
	}
	return nil
}
