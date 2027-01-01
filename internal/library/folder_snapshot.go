package library

import (
	"bufio"
	"crypto/sha256"
	"encoding/gob"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// A folder snapshot is the published index of one external source (a NAS
// media path) from its last complete scan. It is loaded right after the
// share is mounted, so a boot shows every album at once instead of waiting
// minutes for the walk over thousands of NAS folders; the following scan
// then only reconciles. Files are written only when the index changed.
const folderSnapshotVersion = 1

type folderSnapshotHeader struct {
	Version int
	Source  string
	Root    string
}

// snapshotTrack stores the path relative to the root; the absolute mount
// prefix would otherwise be repeated for every one of 100k+ tracks.
type snapshotTrack struct {
	// Additive gob field: older snapshots remain readable but have no guarded revision until rescanned.
	IndexedRevision string
	ID              string
	Title           string
	Provider        string
	Relative        string
	Resume          string
	Metadata        MediaMetadata
	// Listed and snapshotFolder.Order are additive too; 0 in older files.
	Listed int
}

type snapshotFolder struct {
	ID, Name, Relative, Kind, Cover string
	CoverRelative, EmbeddedRelative string
	Order                           uint32
	Tracks                          []snapshotTrack
}

func relativeTo(root, path string) string {
	if path == "" {
		return ""
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return rel
}

func joinRoot(root, rel string) string {
	if rel == "" {
		return ""
	}
	return filepath.Join(root, rel)
}

func encodeFolderSnapshot(w io.Writer, source, root string, folders []Folder) error {
	enc := gob.NewEncoder(w)
	if err := enc.Encode(folderSnapshotHeader{Version: folderSnapshotVersion, Source: source, Root: root}); err != nil {
		return err
	}
	for _, f := range folders {
		out := snapshotFolder{ID: f.ID, Name: f.Name, Relative: f.Relative, Kind: f.Kind, Cover: f.Cover, Order: uint32(f.order),
			CoverRelative: relativeTo(root, f.CoverPath), EmbeddedRelative: relativeTo(root, f.EmbeddedCoverPath),
			Tracks: make([]snapshotTrack, len(f.Tracks))}
		for i, t := range f.Tracks {
			out.Tracks[i] = snapshotTrack{ID: t.ID, IndexedRevision: t.IndexedRevision, Title: t.Title, Provider: t.Provider, Relative: relativeTo(root, t.Path), Resume: t.ResumePolicy, Metadata: t.Metadata, Listed: t.listed}
		}
		if err := enc.Encode(out); err != nil {
			return err
		}
	}
	return nil
}

// SaveFolderSnapshot writes folders of source (all below root) to path,
// unless the file already holds exactly this index.
func SaveFolderSnapshot(path, source, root string, folders []Folder) (bool, error) {
	sum := sha256.New()
	if err := encodeFolderSnapshot(sum, source, root, folders); err != nil {
		return false, err
	}
	digest := hex.EncodeToString(sum.Sum(nil))
	if previous, err := os.ReadFile(path + ".sum"); err == nil && strings.TrimSpace(string(previous)) == digest {
		if _, err := os.Stat(path); err == nil {
			return false, nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	buffered := bufio.NewWriterSize(tmp, 64<<10)
	werr := encodeFolderSnapshot(buffered, source, root, folders)
	if werr == nil {
		werr = buffered.Flush()
	}
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), path)
	}
	if werr != nil {
		return false, werr
	}
	return true, os.WriteFile(path+".sum", []byte(digest+"\n"), 0o600)
}

// ErrSnapshotMismatch means the snapshot belongs to another source or root
// (configuration changed) or an older format; it must not be published.
var ErrSnapshotMismatch = errors.New("folder snapshot does not match the source")

// LoadFolderSnapshot reads the folders of source saved for root. Repeated
// tag values and per-source strings are shared between tracks.
func LoadFolderSnapshot(path, source, root string) ([]Folder, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	dec := gob.NewDecoder(bufio.NewReaderSize(file, 64<<10))
	var header folderSnapshotHeader
	if err := dec.Decode(&header); err != nil {
		return nil, err
	}
	if header.Version != folderSnapshotVersion || header.Source != source || header.Root != root {
		return nil, ErrSnapshotMismatch
	}
	shared := map[string]string{}
	intern := func(s string) string {
		if s == "" {
			return s
		}
		if v, ok := shared[s]; ok {
			return v
		}
		shared[s] = s
		return s
	}
	var folders []Folder
	for {
		var in snapshotFolder
		if err := dec.Decode(&in); err == io.EOF {
			break
		} else if err != nil {
			return nil, fmt.Errorf("folder snapshot: %w", err)
		}
		f := Folder{ID: in.ID, Name: in.Name, Relative: in.Relative, Source: intern(source), Kind: in.Kind, Cover: in.Cover, order: TrackOrder(in.Order),
			CoverPath: joinRoot(root, in.CoverRelative), EmbeddedCoverPath: joinRoot(root, in.EmbeddedRelative),
			Tracks: make([]Track, len(in.Tracks))}
		for i, t := range in.Tracks {
			meta := t.Metadata
			meta.Artist, meta.AlbumArtist, meta.Album = intern(meta.Artist), intern(meta.AlbumArtist), intern(meta.Album)
			meta.Series, meta.Genre = intern(meta.Series), intern(meta.Genre)
			f.Tracks[i] = Track{ID: t.ID, IndexedRevision: t.IndexedRevision, Title: t.Title, Provider: intern(t.Provider), AccountID: f.Source,
				ResumePolicy: intern(t.Resume), Path: joinRoot(root, t.Relative), Metadata: meta, listed: t.Listed}
		}
		folders = append(folders, f)
	}
	return folders, nil
}

// sameTracks reports whether a rescanned folder is unchanged, so the scan
// can keep sharing the already published slice instead of a second copy.
func sameTracks(a, b []Track) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
