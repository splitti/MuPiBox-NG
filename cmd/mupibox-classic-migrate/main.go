package main

import (
	"archive/zip"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"mupibox/internal/classicmigration"
	"mupibox/internal/server"
	"mupibox/internal/store"
)

func run() error {
	resolveSpotify := flag.String("resolve-spotify-report", "", "resolve deferred album resume entries from a private migration report")
	classicUser := flag.String("classic-user", "", "explicit Classic user ID for deferred Spotify import")
	spotifyAccount := flag.String("spotify-account", "", "confirmed NG Spotify account for deferred import")
	validateOffline := flag.Bool("validate-offline", false, "validate compatible settings using a temporary SQLite database")
	passwordStdin := flag.Bool("admin-password-stdin", false, "read new NG admin password from stdin, only for offline apply")
	profileDir := flag.String("profile-export-dir", "", "private external directory for per-user backups (offline apply)")
	applyDB := flag.String("apply-db", "", "apply portable contents to a fresh stopped NG database")
	mediaRoot := flag.String("media-root", "", "fresh NG media directory, required with -apply-db")
	output := flag.String("output", "", "write portable NG backup to a new file (portable contents)")
	includeMedia := flag.Bool("include-media", false, "include supported local audio and cover files")
	partial := flag.Bool("allow-partial", false, "acknowledge that this is not a full Classic migration")
	flag.Parse()
	if *resolveSpotify != "" {
		if flag.NArg() != 0 || *applyDB == "" || !*partial || *classicUser == "" || *spotifyAccount == "" || *output != "" || *passwordStdin || *validateOffline || *mediaRoot != "" || *profileDir != "" {
			return fmt.Errorf("deferred mode requires -resolve-spotify-report, -classic-user, -spotify-account, -apply-db and -allow-partial only")
		}
		result, err := classicmigration.ResolveSpotifyFile(*applyDB, *resolveSpotify, *classicUser, *spotifyAccount)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	if *classicUser != "" || *spotifyAccount != "" {
		return fmt.Errorf("Spotify account options require deferred mode")
	}
	if flag.NArg() != 1 {
		return fmt.Errorf("usage: mupibox-classic-migrate [-output NG.zip -allow-partial] CLASSIC.zip")
	}
	reader, err := zip.OpenReader(flag.Arg(0))
	if err != nil {
		return err
	}
	defer reader.Close()
	p, err := classicmigration.Read(&reader.Reader)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err = enc.Encode(p.Report); err != nil {
		return err
	}
	if *validateOffline {
		if *applyDB != "" || *output != "" || *passwordStdin {
			return fmt.Errorf("-validate-offline must be used alone")
		}
		dir, err := os.MkdirTemp("", "classic-settings-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		return p.ValidateOfflineSettings(filepath.Join(dir, "settings.db"))
	}
	if *profileDir != "" && *applyDB == "" {
		return fmt.Errorf("-profile-export-dir requires -apply-db")
	}
	if *passwordStdin && *applyDB == "" {
		return fmt.Errorf("-admin-password-stdin requires -apply-db")
	}
	if *applyDB != "" {
		var hash string
		if *passwordStdin {
			raw, err := io.ReadAll(io.LimitReader(os.Stdin, 130))
			if err != nil {
				return err
			}
			hash, err = server.HashMigrationAdminPassword(strings.TrimSuffix(string(raw), "\n"))
			if err != nil {
				return err
			}
		}
		if *output != "" || *mediaRoot == "" || !*partial {
			return fmt.Errorf("-apply-db requires -media-root and -allow-partial, and excludes -output")
		}
		dir, err := os.MkdirTemp(filepath.Dir(*applyDB), ".classic-migration-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		if err = p.ApplyOffline(dir, *applyDB, *mediaRoot); err != nil {
			return err
		}
		if *profileDir != "" {
			if err = p.ExportProfiles(*applyDB, *profileDir); err != nil {
				return err
			}
		}
		if hash != "" {
			s, err := store.Open(*applyDB)
			if err != nil {
				return err
			}
			defer s.Close()
			return s.SaveAdminPasswordHash(hash)
		}
		return nil
	}
	if *mediaRoot != "" {
		return fmt.Errorf("-media-root requires -apply-db")
	}
	if *output == "" {
		return nil
	}
	if !*partial {
		return fmt.Errorf("partial conversion requires -allow-partial; original archive remains unchanged")
	}
	// Stage on destination filesystem, not the RAM-backed /tmp on DietPi.
	dir, err := os.MkdirTemp(filepath.Dir(*output), ".classic-migration-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	db := filepath.Join(dir, "snapshot.db")
	if err = p.WriteDatabase(filepath.Join(dir, "work.db"), db); err != nil {
		return err
	}
	var media []classicmigration.MediaFile
	if *includeMedia {
		media = p.Media
	}
	return classicmigration.WriteBackup(*output, db, media)
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
