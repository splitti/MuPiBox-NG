package library

import (
	"path/filepath"
	"sort"
	"strings"
)

type MetadataAlbum struct {
	ID         string
	Name       string
	Artist     string
	FolderID   string
	Cover      string
	TrackCount int
}

type MetadataArtist struct {
	ID     string
	Name   string
	Albums []MetadataAlbum
}

type MetadataEpisode struct {
	ID       string
	Name     string
	Number   int
	FolderID string
	Cover    string
	Tracks   int
}

type MetadataSeries struct {
	ID       string
	Name     string
	Episodes []MetadataEpisode
}

type MetadataIndex struct {
	Artists  []MetadataArtist
	Albums   []MetadataAlbum
	Series   []MetadataSeries
	Playable map[string]Folder
}

func (m MetadataIndex) HasContent() bool {
	return len(m.Artists) > 0 || len(m.Albums) > 0 || len(m.Series) > 0
}

func normalizedMetadataKey(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(value)), " "))
}

func metadataArtist(meta MediaMetadata) string {
	if strings.TrimSpace(meta.AlbumArtist) != "" {
		return strings.TrimSpace(meta.AlbumArtist)
	}
	return strings.TrimSpace(meta.Artist)
}

type metadataTrackRef struct {
	track      Track
	cover      string
	folderName string
}

type metadataGroup struct {
	name   string
	artist string
	number int
	cover  string
	tracks []Track
}

func appendMetadataTrack(group *metadataGroup, ref metadataTrackRef) {
	group.tracks = append(group.tracks, ref.track)
	if group.cover == "" || group.cover == DefaultCover {
		if ref.cover != "" && ref.cover != DefaultCover {
			group.cover = ref.cover
		}
	}
	if group.cover == "" {
		group.cover = DefaultCover
	}
}

// tagNumbersLess compares disc, track and episode number, in this order.
// decided is false when none of them tells the two apart. Files without a
// number follow the numbered ones.
func tagNumbersLess(a, b MediaMetadata) (less, decided bool) {
	for _, pair := range [...][2]int{
		{a.DiscNumber, b.DiscNumber}, {a.TrackNumber, b.TrackNumber}, {a.EpisodeNumber, b.EpisodeNumber},
	} {
		if pair[0] == pair[1] {
			continue
		}
		return pair[0] != 0 && (pair[1] == 0 || pair[0] < pair[1]), true
	}
	return false, false
}

// sortMetadataTracks orders by the numbers in the tags. Where they are missing
// or equal the file name decides, not the title: "01 - Start", "02 - Adventure"
// is the order the owner gave the files.
func sortMetadataTracks(tracks []Track) {
	sort.Stable(sortableTracks(tracks))
	sort.SliceStable(tracks, func(i, j int) bool {
		less, _ := tagNumbersLess(tracks[i].Metadata, tracks[j].Metadata)
		return less
	})
}

func virtualMetadataFolder(prefix, key string, group metadataGroup) Folder {
	tracks := append([]Track(nil), group.tracks...)
	sortMetadataTracks(tracks)
	cover := group.cover
	if cover == "" {
		cover = DefaultCover
	}
	return Folder{
		ID:       id(prefix + "\x00" + key),
		Name:     group.name,
		Relative: "@metadata/" + prefix + "/" + key,
		Kind:     prefix,
		Tracks:   tracks,
		Cover:    cover,
	}
}

func (l *Library) rebuildMetadataIndex() {
	index := MetadataIndex{Playable: map[string]Folder{}}
	albumGroups := map[string]*metadataGroup{}
	artistAlbums := map[string]map[string]bool{}
	artistNames := map[string]string{}
	seriesEpisodeGroups := map[string]*metadataGroup{}
	seriesEpisodes := map[string]map[string]bool{}
	seriesNames := map[string]string{}

	for _, folder := range l.Folders {
		if folder.Source != "" || folder.Kind != "" {
			continue
		}
		for _, track := range folder.Tracks {
			meta := track.Metadata
			artist := metadataArtist(meta)
			album := strings.TrimSpace(meta.Album)
			if album != "" {
				albumKey := normalizedMetadataKey(artist) + "\x00" + normalizedMetadataKey(album)
				group := albumGroups[albumKey]
				if group == nil {
					group = &metadataGroup{name: album, artist: artist, cover: folder.Cover}
					albumGroups[albumKey] = group
				}
				appendMetadataTrack(group, metadataTrackRef{track: track, cover: folder.Cover, folderName: folder.Name})
				if artist != "" {
					artistKey := normalizedMetadataKey(artist)
					artistNames[artistKey] = artist
					if artistAlbums[artistKey] == nil {
						artistAlbums[artistKey] = map[string]bool{}
					}
					artistAlbums[artistKey][albumKey] = true
				}
			}

			series := strings.TrimSpace(meta.Series)
			if series == "" {
				continue
			}
			seriesKey := normalizedMetadataKey(series)
			seriesNames[seriesKey] = series
			episodeName := album
			if normalizedMetadataKey(episodeName) == seriesKey {
				episodeName = ""
			}
			if episodeName == "" {
				episodeName = strings.TrimSpace(folder.Name)
			}
			if episodeName == "" || episodeName == "." {
				episodeName = strings.TrimSpace(meta.Title)
			}
			if episodeName == "" {
				episodeName = strings.TrimSuffix(filepath.Base(track.Path), filepath.Ext(track.Path))
			}
			episodeNumber := meta.EpisodeNumber
			if episodeNumber == 0 {
				episodeNumber = meta.TrackNumber
			}
			episodeKey := seriesKey + "\x00" + normalizedMetadataKey(episodeName)
			group := seriesEpisodeGroups[episodeKey]
			if group == nil {
				group = &metadataGroup{name: episodeName, number: episodeNumber, cover: folder.Cover}
				seriesEpisodeGroups[episodeKey] = group
			}
			if group.number == 0 && episodeNumber != 0 {
				group.number = episodeNumber
			}
			appendMetadataTrack(group, metadataTrackRef{track: track, cover: folder.Cover, folderName: folder.Name})
			if seriesEpisodes[seriesKey] == nil {
				seriesEpisodes[seriesKey] = map[string]bool{}
			}
			seriesEpisodes[seriesKey][episodeKey] = true
		}
	}

	albumByKey := map[string]MetadataAlbum{}
	for key, group := range albumGroups {
		folder := virtualMetadataFolder("metadata-album", key, *group)
		index.Playable[folder.ID] = folder
		album := MetadataAlbum{ID: id("album-view\x00" + key), Name: group.name, Artist: group.artist, FolderID: folder.ID, Cover: folder.Cover, TrackCount: len(folder.Tracks)}
		albumByKey[key] = album
		index.Albums = append(index.Albums, album)
	}
	sort.SliceStable(index.Albums, func(i, j int) bool {
		if naturalLess(index.Albums[i].Name, index.Albums[j].Name) {
			return true
		}
		if naturalLess(index.Albums[j].Name, index.Albums[i].Name) {
			return false
		}
		return naturalLess(index.Albums[i].Artist, index.Albums[j].Artist)
	})

	for artistKey, albumKeys := range artistAlbums {
		artist := MetadataArtist{ID: id("artist-view\x00" + artistKey), Name: artistNames[artistKey], Albums: []MetadataAlbum{}}
		for albumKey := range albumKeys {
			if album, ok := albumByKey[albumKey]; ok {
				artist.Albums = append(artist.Albums, album)
			}
		}
		sort.SliceStable(artist.Albums, func(i, j int) bool { return naturalLess(artist.Albums[i].Name, artist.Albums[j].Name) })
		index.Artists = append(index.Artists, artist)
	}
	sort.SliceStable(index.Artists, func(i, j int) bool { return naturalLess(index.Artists[i].Name, index.Artists[j].Name) })

	for seriesKey, episodeKeys := range seriesEpisodes {
		series := MetadataSeries{ID: id("series-view\x00" + seriesKey), Name: seriesNames[seriesKey], Episodes: []MetadataEpisode{}}
		for episodeKey := range episodeKeys {
			group := seriesEpisodeGroups[episodeKey]
			if group == nil {
				continue
			}
			folder := virtualMetadataFolder("metadata-episode", episodeKey, *group)
			index.Playable[folder.ID] = folder
			series.Episodes = append(series.Episodes, MetadataEpisode{ID: id("episode-view\x00" + episodeKey), Name: group.name, Number: group.number, FolderID: folder.ID, Cover: folder.Cover, Tracks: len(folder.Tracks)})
		}
		sort.SliceStable(series.Episodes, func(i, j int) bool {
			a, b := series.Episodes[i], series.Episodes[j]
			if a.Number != b.Number && (a.Number != 0 || b.Number != 0) {
				if a.Number == 0 {
					return false
				}
				if b.Number == 0 {
					return true
				}
				return a.Number < b.Number
			}
			return naturalLess(a.Name, b.Name)
		})
		index.Series = append(index.Series, series)
	}
	sort.SliceStable(index.Series, func(i, j int) bool { return naturalLess(index.Series[i].Name, index.Series[j].Name) })
	l.Metadata = index
}

func (l *Library) MetadataArtist(id string) (MetadataArtist, bool) {
	for _, artist := range l.Metadata.Artists {
		if artist.ID == id {
			return artist, true
		}
	}
	return MetadataArtist{}, false
}

func (l *Library) MetadataSeries(id string) (MetadataSeries, bool) {
	for _, series := range l.Metadata.Series {
		if series.ID == id {
			return series, true
		}
	}
	return MetadataSeries{}, false
}
