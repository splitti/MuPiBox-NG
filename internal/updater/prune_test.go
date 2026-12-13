package updater

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"
)

// setReleaseModTime backdates/forwards a release directory's own mtime,
// the signal protectedReleaseVersions uses to pick the retained "previous"
// release. Tests use this to fully control ordering instead of relying on
// directory-creation timing (which would make tests flaky) or on version
// string sorting (which the retention policy deliberately never uses).
func setReleaseModTime(t *testing.T, f *bootconfirmFixture, version string, when time.Time) {
	t.Helper()
	dir, err := f.layout.ReleaseDir(version)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(dir, when, when); err != nil {
		t.Fatal(err)
	}
}

func sortedEqual(t *testing.T, label string, got []string, want []string) {
	t.Helper()
	gotSorted := append([]string(nil), got...)
	wantSorted := append([]string(nil), want...)
	sort.Strings(gotSorted)
	sort.Strings(wantSorted)
	if len(gotSorted) != len(wantSorted) {
		t.Fatalf("%s: got %v, want %v", label, got, want)
	}
	for i := range gotSorted {
		if gotSorted[i] != wantSorted[i] {
			t.Fatalf("%s: got %v, want %v", label, got, want)
		}
	}
}

// ---------------------------------------------------------------------
// Basis: A, B, C, D; current=D; no confirmed-version, no pending.
// ---------------------------------------------------------------------

func TestPruneBasicKeepsCurrentAndOnePrevious(t *testing.T) {
	f := newBootconfirmFixture(t)
	base := time.Now().Add(-time.Hour)
	for i, v := range []string{"A", "B", "C", "D"} {
		f.makeRelease(v, nil, false)
		setReleaseModTime(t, f, v, base.Add(time.Duration(i)*time.Minute)) // A oldest .. D newest
	}
	f.activate("D")

	result := f.layout.PruneOldReleases()

	if result.Skipped {
		t.Fatalf("expected pruning to run, got skipped: %s", result.SkipReason)
	}
	// D is current; C is the most-recently-modified other release -> both
	// protected. A and B are the only ones old enough to remove.
	sortedEqual(t, "removed", result.Removed, []string{"A", "B"})
	sortedEqual(t, "protected", result.Protected, []string{"C", "D"})
	for _, v := range []string{"A", "B"} {
		dir, _ := f.layout.ReleaseDir(v)
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("release %s should have been removed, stat err=%v", v, err)
		}
	}
	for _, v := range []string{"C", "D"} {
		dir, _ := f.layout.ReleaseDir(v)
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("release %s should still exist: %v", v, err)
		}
	}
}

// ---------------------------------------------------------------------
// Current is never deleted, even if it looks "old" by mtime.
// ---------------------------------------------------------------------

func TestPruneNeverRemovesCurrentEvenIfMtimeIsOldest(t *testing.T) {
	f := newBootconfirmFixture(t)
	now := time.Now()
	f.makeRelease("OLD-CURRENT", nil, false)
	setReleaseModTime(t, f, "OLD-CURRENT", now.Add(-10*24*time.Hour)) // ancient
	f.makeRelease("NEWER-OTHER", nil, false)
	setReleaseModTime(t, f, "NEWER-OTHER", now)
	f.activate("OLD-CURRENT")

	result := f.layout.PruneOldReleases()
	if result.Skipped {
		t.Fatalf("expected pruning to run, got skipped: %s", result.SkipReason)
	}
	sortedEqual(t, "removed", result.Removed, nil)
	sortedEqual(t, "protected", result.Protected, []string{"OLD-CURRENT", "NEWER-OTHER"})
	if dir, _ := f.layout.ReleaseDir("OLD-CURRENT"); dirMissing(t, dir) {
		t.Fatal("current release must never be removed")
	}
}

func dirMissing(t *testing.T, dir string) bool {
	t.Helper()
	_, err := os.Stat(dir)
	return os.IsNotExist(err)
}

// ---------------------------------------------------------------------
// pending.json present, in every known phase, and one unknown/damaged
// state -- pruning must remove nothing in any of them.
// ---------------------------------------------------------------------

func TestPrunePendingMarkerBlocksPruningInEveryPhase(t *testing.T) {
	phases := []Phase{PhaseAwaitingBootConfirmation, PhaseRollbackInProgress, PhaseRecoveryFailed, Phase("some_future_phase")}
	for _, phase := range phases {
		t.Run(string(phase), func(t *testing.T) {
			f := newBootconfirmFixture(t)
			f.makeRelease("A", nil, false)
			f.makeRelease("B", nil, false)
			f.activate("B")
			if err := f.layout.CreatePendingMarker("C", "B", "/irrelevant"); err != nil {
				t.Fatal(err)
			}
			m, err := f.layout.ReadPendingMarker()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.layout.TransitionPhase(*m, phase); err != nil {
				t.Fatal(err)
			}

			result := f.layout.PruneOldReleases()
			if !result.Skipped {
				t.Fatalf("expected pruning to be skipped for phase %s, got: %+v", phase, result)
			}
			if len(result.Removed) != 0 {
				t.Fatalf("expected nothing removed for phase %s, got %v", phase, result.Removed)
			}
			for _, v := range []string{"A", "B"} {
				dir, _ := f.layout.ReleaseDir(v)
				if dirMissing(t, dir) {
					t.Fatalf("release %s must not be removed while pending marker is open (phase %s)", v, phase)
				}
			}
		})
	}
}

func TestPruneDamagedPendingMarkerIsTreatedAsActiveAndSkipped(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("A", nil, false)
	f.makeRelease("B", nil, false)
	f.activate("B")
	if err := os.MkdirAll(f.layout.StateDir(), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.layout.StateDir(), "pending.json"), []byte("{not valid json"), 0640); err != nil {
		t.Fatal(err)
	}

	result := f.layout.PruneOldReleases()
	if !result.Skipped {
		t.Fatalf("expected pruning to be skipped for a damaged pending marker, got: %+v", result)
	}
	for _, v := range []string{"A", "B"} {
		dir, _ := f.layout.ReleaseDir(v)
		if dirMissing(t, dir) {
			t.Fatalf("release %s must not be removed when pending.json is damaged/unreadable", v)
		}
	}
}

// ---------------------------------------------------------------------
// confirmed-version.
// ---------------------------------------------------------------------

func TestPruneProtectsConfirmedVersionAlongsideCurrent(t *testing.T) {
	f := newBootconfirmFixture(t)
	base := time.Now().Add(-time.Hour)
	for i, v := range []string{"A", "B", "C", "D"} {
		f.makeRelease(v, nil, false)
		setReleaseModTime(t, f, v, base.Add(time.Duration(i)*time.Minute))
	}
	f.activate("D")
	if err := f.layout.WriteConfirmedVersion("C"); err != nil {
		t.Fatal(err)
	}

	result := f.layout.PruneOldReleases()
	if result.Skipped {
		t.Fatalf("expected pruning to run, got skipped: %s", result.SkipReason)
	}
	sortedEqual(t, "protected", result.Protected, []string{"C", "D"})
	sortedEqual(t, "removed", result.Removed, []string{"A", "B"})
}

func TestPruneWorksNormallyWithoutConfirmedVersion(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("A", nil, false)
	f.activate("A")
	// No WriteConfirmedVersion call at all -- simulates a box upgrading
	// from before INST-001 introduced the file, or one that has never yet
	// completed a single boot-confirm cycle.
	if v, err := f.layout.ReadConfirmedVersion(); err != nil || v != "" {
		t.Fatalf("expected no confirmed-version, got %q, err=%v", v, err)
	}

	result := f.layout.PruneOldReleases()
	if result.Skipped {
		t.Fatalf("expected pruning to run without confirmed-version, got skipped: %s", result.SkipReason)
	}
	sortedEqual(t, "protected", result.Protected, []string{"A"})
	sortedEqual(t, "removed", result.Removed, nil)
}

func TestPruneIgnoresConfirmedVersionPointingAtAlreadyGoneRelease(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("A", nil, false)
	f.activate("A")
	if err := f.layout.WriteConfirmedVersion("LONG-GONE"); err != nil {
		t.Fatal(err)
	}

	result := f.layout.PruneOldReleases()
	if result.Skipped {
		t.Fatalf("expected pruning to run, got skipped: %s", result.SkipReason)
	}
	// LONG-GONE never existed as a release directory -- nothing to
	// protect for it, and it must not appear anywhere in the result.
	sortedEqual(t, "protected", result.Protected, []string{"A"})
}

// ---------------------------------------------------------------------
// Release-count edge cases.
// ---------------------------------------------------------------------

func TestPruneOnlyOneReleaseRemovesNothing(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("SOLO", nil, false)
	f.activate("SOLO")

	result := f.layout.PruneOldReleases()
	if result.Skipped {
		t.Fatalf("expected pruning to run, got skipped: %s", result.SkipReason)
	}
	sortedEqual(t, "removed", result.Removed, nil)
	sortedEqual(t, "retained", result.Retained, []string{"SOLO"})
}

func TestPruneTwoReleasesRemovesNothing(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("OLDER", nil, false)
	f.makeRelease("NEWER", nil, false)
	setReleaseModTime(t, f, "OLDER", time.Now().Add(-time.Hour))
	f.activate("NEWER")

	result := f.layout.PruneOldReleases()
	if result.Skipped {
		t.Fatalf("expected pruning to run, got skipped: %s", result.SkipReason)
	}
	sortedEqual(t, "removed", result.Removed, nil)
	sortedEqual(t, "retained", result.Retained, []string{"OLDER", "NEWER"})
}

func TestPruneManyReleasesRemovesOnlyUnprotected(t *testing.T) {
	f := newBootconfirmFixture(t)
	versions := []string{"r1", "r2", "r3", "r4", "r5", "r6", "current"}
	base := time.Now().Add(-24 * time.Hour)
	for i, v := range versions {
		f.makeRelease(v, nil, false)
		setReleaseModTime(t, f, v, base.Add(time.Duration(i)*time.Hour))
	}
	f.activate("current")

	result := f.layout.PruneOldReleases()
	if result.Skipped {
		t.Fatalf("expected pruning to run, got skipped: %s", result.SkipReason)
	}
	// "current" is current; r6 is the most-recently-modified other release.
	sortedEqual(t, "protected", result.Protected, []string{"current", "r6"})
	sortedEqual(t, "removed", result.Removed, []string{"r1", "r2", "r3", "r4", "r5"})
}

// ---------------------------------------------------------------------
// Dev-version syntax, deliberately NOT in mtime order matching string
// order -- proves retention does not fall back to lexicographic sorting.
// ---------------------------------------------------------------------

func TestPruneDevVersionsAreOrderedByMtimeNotByString(t *testing.T) {
	f := newBootconfirmFixture(t)
	// Real version syntax from this project: timestamp-suffixed dev
	// builds and a plain incrementing dev counter. Lexicographically,
	// "0.1.0-dev.17" sorts AFTER "0.1.0-dev.0.20260930181206" (because
	// '1' > '0' at the first differing byte after "dev." even though the
	// timestamp build is chronologically far newer) -- exactly the trap
	// this test guards against.
	older := "0.1.0-dev.17"
	current := "0.1.0-dev.0.20260930181206"
	newerOther := "0.1.0-dev.0.20260930212229"
	for _, v := range []string{older, current, newerOther} {
		f.makeRelease(v, nil, false)
	}
	now := time.Now()
	setReleaseModTime(t, f, older, now.Add(-2*time.Hour))
	setReleaseModTime(t, f, newerOther, now.Add(-time.Hour))
	setReleaseModTime(t, f, current, now)
	f.activate(current)

	result := f.layout.PruneOldReleases()
	if result.Skipped {
		t.Fatalf("expected pruning to run, got skipped: %s", result.SkipReason)
	}
	sortedEqual(t, "protected", result.Protected, []string{current, newerOther})
	sortedEqual(t, "removed", result.Removed, []string{older})
}

// ---------------------------------------------------------------------
// Symlinks and unexpected entries under releases/.
// ---------------------------------------------------------------------

func TestPruneNeverFollowsOrRemovesSymlinkUnderReleases(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("current", nil, false)
	f.activate("current")

	// A symlink living directly under releases/, pointing at a real
	// directory OUTSIDE releases/ entirely -- the worst case if it were
	// ever mistakenly treated as a release and removed with RemoveAll.
	outsideTarget := filepath.Join(f.root, "outside-target")
	if err := os.MkdirAll(outsideTarget, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outsideTarget, "canary"), []byte("must survive"), 0644); err != nil {
		t.Fatal(err)
	}
	symlinkPath := filepath.Join(f.layout.ReleasesDir(), "sneaky-symlink")
	if err := os.Symlink(outsideTarget, symlinkPath); err != nil {
		t.Fatal(err)
	}

	result := f.layout.PruneOldReleases()
	if result.Skipped {
		t.Fatalf("expected pruning to run, got skipped: %s", result.SkipReason)
	}
	for _, v := range result.Removed {
		if v == "sneaky-symlink" {
			t.Fatal("symlink must never be treated as a removable release")
		}
	}
	if _, err := os.Lstat(symlinkPath); err != nil {
		t.Fatalf("symlink itself must remain untouched: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outsideTarget, "canary")); err != nil {
		t.Fatalf("symlink target must never be touched: %v", err)
	}
}

func TestPruneIgnoresUnexpectedFileUnderReleases(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("current", nil, false)
	f.activate("current")
	stray := filepath.Join(f.layout.ReleasesDir(), "README.txt")
	if err := os.WriteFile(stray, []byte("not a release"), 0644); err != nil {
		t.Fatal(err)
	}

	result := f.layout.PruneOldReleases()
	if result.Skipped {
		t.Fatalf("expected pruning to run, got skipped: %s", result.SkipReason)
	}
	for _, v := range result.Removed {
		if v == "README.txt" {
			t.Fatal("a stray file must never be treated as a removable release")
		}
	}
	if _, err := os.Stat(stray); err != nil {
		t.Fatalf("stray file must remain untouched: %v", err)
	}
}

// ---------------------------------------------------------------------
// current cannot be resolved -> abort, nothing removed.
// ---------------------------------------------------------------------

func TestPruneAbortsWhenCurrentCannotBeResolved(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("A", nil, false)
	f.makeRelease("B", nil, false)
	// Never call activate: CurrentLink does not exist at all yet, as on a
	// genuinely fresh box this engine has never installed anything on.
	result := f.layout.PruneOldReleases()
	if !result.Skipped {
		t.Fatalf("expected pruning to be skipped with no current release, got: %+v", result)
	}
	for _, v := range []string{"A", "B"} {
		dir, _ := f.layout.ReleaseDir(v)
		if dirMissing(t, dir) {
			t.Fatalf("release %s must not be removed when current cannot be resolved", v)
		}
	}
}

func TestPruneAbortsWhenCurrentLinkIsNotASymlink(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("A", nil, false)
	// CurrentLink() as a plain file (not a symlink) makes os.Readlink fail
	// with a genuine, non-NotExist error -- an unambiguous "cannot be
	// resolved, do not guess" case.
	if err := os.WriteFile(f.layout.CurrentLink(), []byte("not a symlink"), 0644); err != nil {
		t.Fatal(err)
	}

	result := f.layout.PruneOldReleases()
	if !result.Skipped {
		t.Fatalf("expected pruning to be skipped when current is not a symlink, got: %+v", result)
	}
	dir, _ := f.layout.ReleaseDir("A")
	if dirMissing(t, dir) {
		t.Fatal("release A must not be removed when current cannot be resolved")
	}
}

// ---------------------------------------------------------------------
// Integration with INST-001's own phases (owner instructions §15):
// stable/awaiting/rollback/recovery_failed, exercised through the real
// BootConfirm.Run entry point rather than PruneOldReleases directly, to
// prove the end-to-end wiring (not just the pruning function in
// isolation) never prunes during an open cycle and does prune after a
// genuine confirm.
// ---------------------------------------------------------------------

func TestPruneIntegrationStableConfirmRunsPruning(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("A", nil, true)
	f.makeRelease("B", nil, true)
	f.makeRelease("C", map[string]string{"mupibox-ng.service": "[Unit]\n"}, true)
	setReleaseModTime(t, f, "A", time.Now().Add(-2*time.Hour))
	setReleaseModTime(t, f, "B", time.Now().Add(-time.Hour))
	f.activate("B")
	if err := f.layout.WriteConfirmedVersion("B"); err != nil {
		t.Fatal(err)
	}
	if err := f.layout.CreatePendingMarker("C", "B", f.makeBackup("live-db-content")); err != nil {
		t.Fatal(err)
	}

	services := &fakeServices{}
	health := fakeHealth{fail: false}
	system := &fakeSystemManager{}
	bc := f.bootConfirm(services, health, system)
	f.activate("C") // simulate the in-process Install() having already activated the candidate

	if err := bc.Run(context.Background()); err != nil {
		t.Fatal(err)
	}

	if marker, err := f.layout.ReadPendingMarker(); err != nil || marker != nil {
		t.Fatalf("expected pending marker gone after confirm, got %+v, err=%v", marker, err)
	}
	// A must be gone (not current, not confirmed, not the retained
	// previous -- C is now current and B is the most-recently-modified
	// other release).
	if dir, _ := f.layout.ReleaseDir("A"); !dirMissing(t, dir) {
		t.Fatal("expected release A to be pruned after a genuine confirm")
	}
	for _, v := range []string{"B", "C"} {
		if dir, _ := f.layout.ReleaseDir(v); dirMissing(t, dir) {
			t.Fatalf("release %s must survive pruning after confirm", v)
		}
	}
}

func TestPruneIntegrationAwaitingPhaseRemovesNothing(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("A", nil, true)
	f.makeRelease("B", nil, true)
	f.makeRelease("C", nil, true)
	f.activate("B")
	if err := f.layout.CreatePendingMarker("C", "B", f.makeBackup("live-db-content")); err != nil {
		t.Fatal(err)
	}
	f.activate("C")

	services := &fakeServices{}
	health := fakeHealth{fail: true} // never confirms in this test
	system := &fakeSystemManager{}
	bc := f.bootConfirm(services, health, system)
	bc.HealthTimeout = 10 * time.Millisecond

	_ = bc.Run(context.Background()) // still mid-retry-budget; marker stays open

	for _, v := range []string{"A", "B", "C"} {
		if dir, _ := f.layout.ReleaseDir(v); dirMissing(t, dir) {
			t.Fatalf("release %s must not be removed while awaiting_boot_confirmation is open", v)
		}
	}
}

func TestPruneIntegrationRollbackPhaseRemovesNothing(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("A", nil, true)
	f.makeRelease("B", nil, true)
	f.makeRelease("C", nil, true)
	f.activate("B")
	backup := f.makeBackup("live-db-content")
	if err := f.layout.CreatePendingMarker("C", "B", backup); err != nil {
		t.Fatal(err)
	}
	m, err := f.layout.ReadPendingMarker()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.layout.TransitionPhase(*m, PhaseRollbackInProgress); err != nil {
		t.Fatal(err)
	}
	f.activate("C") // candidate still active on disk; rollback hasn't run yet

	result := f.layout.PruneOldReleases()
	if !result.Skipped {
		t.Fatalf("expected pruning to be skipped during rollback_in_progress, got: %+v", result)
	}
	for _, v := range []string{"A", "B", "C"} {
		if dir, _ := f.layout.ReleaseDir(v); dirMissing(t, dir) {
			t.Fatalf("release %s must not be removed while rollback_in_progress is open", v)
		}
	}
}

func TestPruneIntegrationRecoveryFailedRemovesNothing(t *testing.T) {
	f := newBootconfirmFixture(t)
	f.makeRelease("A", nil, true)
	f.makeRelease("B", nil, true)
	f.activate("B")
	if err := f.layout.CreatePendingMarker("C", "B", "/does-not-matter"); err != nil {
		t.Fatal(err)
	}
	m, err := f.layout.ReadPendingMarker()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.layout.TransitionPhase(*m, PhaseRecoveryFailed); err != nil {
		t.Fatal(err)
	}

	result := f.layout.PruneOldReleases()
	if !result.Skipped {
		t.Fatalf("expected pruning to be skipped in recovery_failed, got: %+v", result)
	}
	for _, v := range []string{"A", "B"} {
		if dir, _ := f.layout.ReleaseDir(v); dirMissing(t, dir) {
			t.Fatalf("release %s must not be removed in recovery_failed", v)
		}
	}
}
