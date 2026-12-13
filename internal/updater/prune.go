// Package updater, this file: INST-002 best-effort pruning of obsolete
// release directories under releases/.
//
// Deliberately kept out of bootconfirm.go's recovery/rollback machinery
// entirely: pruning is pure disk-space hygiene, not part of INST-001's
// crash-safety contract, and must never be able to influence it. The two
// are connected by exactly one call (PruneOldReleases, invoked at the end
// of runAwaiting's confirm-success branch in bootconfirm.go) and by
// PruneOldReleases re-checking pending.json itself before doing anything,
// so even a future caller that forgets the "only after confirmation"
// rule cannot prune during an open update/rollback cycle.
//
// Policy (see the owner's INST-002 instructions for the full reasoning):
//
//   - Never runs while <Root>/state/pending.json exists, in any phase --
//     known (awaiting_boot_confirmation, rollback_in_progress,
//     recovery_failed) or unknown/future. No attempt is made to be
//     "smart" about which phase might allow partial pruning.
//   - Protects, at minimum: the current release, state/confirmed-version
//     (if it names a release that still exists), and the single most-
//     recently-modified OTHER release directory (the "keep one previous
//     version" retention rule) -- always computed together as one set by
//     protectedReleaseVersions, never as scattered ad-hoc checks.
//   - Only ever deletes a plain, real directory directly under
//     ReleasesDir() whose name matches versionDirName (the same safe-path
//     regex ReleaseDir() itself enforces on every write). Symlinks and any
//     other non-directory entries are skipped and logged, never followed,
//     never removed.
//   - Any ambiguity anywhere in the above -- current cannot be resolved,
//     confirmed-version or the release listing cannot be read, a
//     candidate's name somehow fails the safe-path check anyway -- aborts
//     the whole run with nothing removed. False negative (an old release
//     stays around) is acceptable; false positive (something needed gets
//     removed) is not.
package updater

import (
	"log"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// releaseCandidate is one real, safely-named directory directly under
// ReleasesDir(), as found by listReleaseCandidates.
type releaseCandidate struct {
	version string
	modTime time.Time
}

// listReleaseCandidates returns every release directory PruneOldReleases
// is even allowed to consider -- a plain directory (never a symlink, even
// one that points at a real directory), directly under ReleasesDir(),
// whose name matches versionDirName. Anything else found there (a
// symlink, a regular file, a directory with an unsafe name) is logged and
// skipped, never touched. A missing ReleasesDir() is treated as "nothing
// to prune" (empty result, no error) -- everything else reading the
// directory is a hard error, since PruneOldReleases must abort rather
// than guess when the release listing itself cannot be trusted.
func (l Layout) listReleaseCandidates() (map[string]releaseCandidate, error) {
	entries, err := os.ReadDir(l.ReleasesDir())
	if os.IsNotExist(err) {
		return map[string]releaseCandidate{}, nil
	}
	if err != nil {
		return nil, err
	}
	candidates := map[string]releaseCandidate{}
	for _, entry := range entries {
		name := entry.Name()
		full := filepath.Join(l.ReleasesDir(), name)
		info, err := os.Lstat(full)
		if err != nil {
			log.Printf("release pruning: cannot stat %s, skipping: %v", name, err)
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			log.Printf("release pruning: skipping symlink under releases/ (never followed or removed): %s", name)
			continue
		}
		if !info.IsDir() {
			log.Printf("release pruning: skipping non-directory entry under releases/: %s", name)
			continue
		}
		if !versionDirName.MatchString(name) {
			log.Printf("release pruning: skipping release directory with unsafe name: %s", name)
			continue
		}
		candidates[name] = releaseCandidate{version: name, modTime: info.ModTime()}
	}
	return candidates, nil
}

// protectedReleaseVersions computes the full set of release versions
// PruneOldReleases must never remove, plus a short human-readable reason
// per version (for logging). candidates is the caller's already-computed
// listReleaseCandidates result, passed in (not recomputed here) so a
// single PruneOldReleases run only ever reads releases/ once. ok is false
// when the set itself could not be determined safely -- current cannot be
// resolved, or confirmed-version cannot be read -- in which case the
// caller must abort the whole pruning run rather than proceed with a
// partial/guessed set. Does NOT itself check pending.json; the caller
// (PruneOldReleases) already established that no update/rollback cycle is
// open before ever calling this.
func (l Layout) protectedReleaseVersions(candidates map[string]releaseCandidate) (map[string]string, bool) {
	current, err := l.CurrentVersion()
	if err != nil {
		log.Printf("release pruning skipped: cannot read current release: %v", err)
		return nil, false
	}
	if current == "" {
		log.Printf("release pruning skipped: no active release (current symlink not set)")
		return nil, false
	}

	confirmed, err := l.ReadConfirmedVersion()
	if err != nil {
		log.Printf("release pruning skipped: cannot read confirmed-version: %v", err)
		return nil, false
	}

	protected := map[string]string{current: "current"}
	if confirmed != "" {
		if _, exists := protected[confirmed]; !exists {
			// Only protects a confirmed-version that still resolves to a
			// real release directory. One that was already removed (or
			// never existed) has nothing left to protect -- see the
			// package doc: confirmed-version is diagnostic-only, never a
			// reason to error out.
			if _, isReal := candidates[confirmed]; isReal {
				protected[confirmed] = "confirmed-version"
			}
		}
	}

	// Retention rule: keep at least one release other than current,
	// independent of confirmed-version (which may be absent, equal to
	// current, or simply not yet introduced on a box upgrading from
	// before INST-001 -- see INST-002 instructions §8/§9). The most-
	// recently-modified other candidate is used as a best-effort proxy
	// for "most recently installed": no reliable local install-order
	// metadata exists anywhere in this codebase (ReleaseHistory in
	// history.go is the signed PUBLIC catalog of what a manifest source
	// offers, not a local record of what was installed on this device and
	// when; status.json is a single overwritten slot, not a log; version
	// strings mix SemVer-ish stable releases with timestamp-suffixed dev
	// builds and are explicitly not assumed sortable). Directory mtime is
	// not perfect either (tar preserves each file's original archive
	// mtime, so it trends towards each release's build time rather than
	// this device's actual install time) but a wrong pick here only ever
	// means the "wrong" (still perfectly real and complete) release is
	// the one kept -- never a safety violation, since current and
	// confirmed-version are protected independently of this heuristic.
	var previous string
	var previousModTime time.Time
	for version, candidate := range candidates {
		if version == current {
			continue
		}
		switch {
		case previous == "":
			previous, previousModTime = version, candidate.modTime
		case candidate.modTime.After(previousModTime):
			previous, previousModTime = version, candidate.modTime
		case candidate.modTime.Equal(previousModTime) && version < previous:
			// Deterministic tie-break only -- real installs essentially
			// never collide at this resolution; this just keeps repeated
			// test runs reproducible.
			previous, previousModTime = version, candidate.modTime
		}
	}
	if previous != "" {
		if _, exists := protected[previous]; !exists {
			protected[previous] = "previous release (retention policy)"
		}
	}

	return protected, true
}

// PruneResult summarizes one PruneOldReleases run. Log lines remain the
// operational record (see the log format in the package doc / INST-002
// instructions); this is for tests and any future diagnostic surface to
// assert on precisely, without scraping logs.
type PruneResult struct {
	// Skipped is true when pruning did not run at all -- an open
	// update/recovery cycle, or a state that could not be determined
	// safely. Removed is always empty when Skipped is true.
	Skipped    bool
	SkipReason string
	Protected  []string // sorted
	Removed    []string // sorted
	Retained   []string // sorted; protected releases plus any candidate left behind due to an error
}

// PruneOldReleases removes release directories under ReleasesDir() that
// are neither the active release, a diagnostic safety reference, nor the
// single retained previous release. It is always best-effort: called only
// after a fully confirmed, stable boot (see bootconfirm.go's
// runAwaiting), never from inside Engine.Install or anywhere a candidate/
// rollback version might still be needed. Every failure mode here is only
// ever logged and reflected in the returned PruneResult -- it can never
// turn a successful update/boot-confirm into a failure, trigger a
// rollback, or block a reboot. See the package doc comment above for the
// full safety contract.
func (l Layout) PruneOldReleases() PruneResult {
	marker, err := l.ReadPendingMarker()
	if err != nil {
		log.Printf("release pruning skipped: update/recovery state is active (cannot read pending marker: %v)", err)
		return PruneResult{Skipped: true, SkipReason: "cannot read pending marker: " + err.Error()}
	}
	if marker != nil {
		log.Printf("release pruning skipped: update/recovery state is active")
		return PruneResult{Skipped: true, SkipReason: "update/recovery state is active"}
	}

	log.Printf("release pruning started")

	candidates, err := l.listReleaseCandidates()
	if err != nil {
		log.Printf("release pruning skipped: cannot list releases: %v", err)
		return PruneResult{Skipped: true, SkipReason: "cannot list releases: " + err.Error()}
	}

	protected, ok := l.protectedReleaseVersions(candidates)
	if !ok {
		// Reason already logged by protectedReleaseVersions.
		return PruneResult{Skipped: true, SkipReason: "protected release set could not be determined safely"}
	}
	protectedList := make([]string, 0, len(protected))
	for version := range protected {
		protectedList = append(protectedList, version)
	}
	sort.Strings(protectedList)
	log.Printf("protected releases: %v", protectedList)

	names := make([]string, 0, len(candidates))
	for name := range candidates {
		names = append(names, name)
	}
	sort.Strings(names) // deterministic order -- easier to reason about in logs/tests

	var removed, retained []string
	for _, name := range names {
		if reason, isProtected := protected[name]; isProtected {
			log.Printf("skipped protected release: %s (%s)", name, reason)
			retained = append(retained, name)
			continue
		}

		releaseDir, err := l.ReleaseDir(name) // re-validates name via versionDirName
		if err != nil {
			log.Printf("release pruning: skipping %s, cannot build safe path: %v", name, err)
			retained = append(retained, name)
			continue
		}
		// versionDirName's character class contains no path separator, so
		// this cannot actually happen -- but PruneOldReleases is the only
		// place in this package that ever calls RemoveAll, so the check is
		// kept explicit rather than trusting the regex alone.
		if filepath.Dir(releaseDir) != filepath.Clean(l.ReleasesDir()) {
			log.Printf("release pruning: refusing to remove %s, computed path escapes releases/: %s", name, releaseDir)
			retained = append(retained, name)
			continue
		}

		if err := os.RemoveAll(releaseDir); err != nil {
			// Conservative and deliberate: a failure removing THIS release
			// does not stop the loop from attempting the others. Each
			// candidate here was already independently confirmed
			// unprotected and safely-pathed, so one failure (e.g. a
			// transient permission issue) carries no risk of cascading
			// into an unsafe decision about a different release -- worst
			// case is one extra release left on disk until the next
			// confirmed boot retries it.
			log.Printf("release pruning: failed to remove %s: %v", name, err)
			retained = append(retained, name)
			continue
		}
		log.Printf("removed old release: %s", name)
		removed = append(removed, name)
	}

	log.Printf("release pruning complete: removed=%d retained=%d", len(removed), len(retained))
	return PruneResult{Protected: protectedList, Removed: removed, Retained: retained}
}
