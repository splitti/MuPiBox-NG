package server

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The formats besides WAV are encoded with ffmpeg, one title after the other
// and at low priority.

type cdFormat struct {
	encoder, extension string
	options            []string
}

var cdFormats = map[string]cdFormat{
	"mp3":  {"libmp3lame", ".mp3", []string{"-q:a", "2"}},
	"aac":  {"aac", ".m4a", []string{"-b:a", "192k"}},
	"flac": {"flac", ".flac", nil},
	"alac": {"alac", ".m4a", nil},
}

var cdImportEncoders = func(ctx context.Context) []byte {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-encoders").Output()
	return out
}

type cdFormatCache struct {
	mu   sync.Mutex
	list []string
}

// formats asks ffmpeg once; a failed question is repeated.
func (c *cdFormatCache) formats(ctx context.Context) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.list) < 2 {
		c.list = cdImportFormats(ctx)
	}
	return c.list
}

// cdImportFormats lists what this box can write: WAV always, the rest if
// ffmpeg has the encoder.
func cdImportFormats(ctx context.Context) []string {
	present := map[string]bool{}
	for _, line := range strings.Split(string(cdImportEncoders(ctx)), "\n") {
		if fields := strings.Fields(line); len(fields) > 1 && strings.HasPrefix(fields[0], "A") {
			present[fields[1]] = true
		}
	}
	out := []string{"wav"}
	for _, name := range []string{"mp3", "aac", "flac", "alac"} {
		if present[cdFormats[name].encoder] {
			out = append(out, name)
		}
	}
	return out
}

func (c *cdFormatCache) valid(ctx context.Context, name string) bool {
	return name == "" || name == "wav" || slices.Contains(c.formats(ctx), name)
}

var encodeCDTrack = func(ctx context.Context, args []string) error {
	cmd := exec.CommandContext(ctx, "nice", append([]string{"-n", "10", "ffmpeg"}, args...)...)
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	cmd.WaitDelay = 2 * time.Second
	return cmd.Run()
}

func cdEncodeArgs(wav, out string, format cdFormat, tags cdImportTags, index int) []string {
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-i", wav, "-map", "0:a", "-map_metadata", "-1", "-c:a", format.encoder}
	args = append(args, format.options...)
	artist := tags.Tracks[index].Artist
	if artist == "" {
		artist = tags.AlbumArtist
	}
	for _, field := range [][2]string{{"title", tags.Tracks[index].Title}, {"artist", artist}, {"album", tags.Album},
		{"album_artist", tags.AlbumArtist}, {"date", tags.Year}, {"genre", tags.Genre},
		{"track", strconv.Itoa(index+1) + "/" + strconv.Itoa(len(tags.Tracks))}, {"disc", strconv.Itoa(tags.DiscNumber)}} {
		if field[1] != "" {
			args = append(args, "-metadata", field[0]+"="+field[1])
		}
	}
	return append(args, out)
}

// convertCDTrack replaces base.wav by the chosen format; both are absolute
// paths inside the staging folder.
func convertCDTrack(ctx context.Context, base, name string, tags cdImportTags, index int) error {
	format, ok := cdFormats[name]
	if !ok {
		return errors.New("unknown audio format")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	if err := encodeCDTrack(ctx, cdEncodeArgs(base+".wav", base+format.extension, format, tags, index)); err != nil {
		return err
	}
	if info, err := os.Stat(base + format.extension); err != nil || info.Size() == 0 {
		return errors.New("empty result")
	}
	return os.Remove(base + ".wav")
}
