package updater

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Persistent update log. DietPi keeps the journal in RAM and every update
// ends with a reboot, so without this file nothing of an update survives.
// One file per update: scripts/run-artifact-update.sh starts it (and names
// it in "current"), the updater writes its stages into it through the
// wrapper, mupibox-boot-confirm appends the boot confirmation and
// scripts/run-post-update-sync.sh the host sync after the reboot. The
// admin page reads the files (group mupibox, setgid directory).

const (
	DefaultUpdateLogDir = "/var/lib/mupibox-ng/updates/logs"
	updateLogPointer    = "current"
	updateLogKeep       = 15
)

// UpdateLogName is the file name for an update to version started at t.
func UpdateLogName(t time.Time, version string) string {
	return t.Format("20060102-150405") + "-" + version + ".log"
}

func ensureUpdateLogDir(dir string) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	if group, err := user.LookupGroup("mupibox"); err == nil {
		if gid, err := strconv.Atoi(group.Gid); err == nil {
			_ = os.Chown(dir, 0, gid)
		}
	}
	return os.Chmod(dir, 0o750|os.ModeSetgid)
}

// OpenUpdateLog appends to the log of the update to version that the
// wrapper started, or starts a new one (an update from the terminal or
// from an older release without the wrapper log).
func OpenUpdateLog(dir, version string) (*os.File, error) {
	if err := ensureUpdateLogDir(dir); err != nil {
		return nil, err
	}
	name := ""
	if raw, err := os.ReadFile(filepath.Join(dir, updateLogPointer)); err == nil {
		candidate := filepath.Base(strings.TrimSpace(string(raw)))
		if version != "" && strings.HasSuffix(candidate, "-"+version+".log") {
			if _, err := os.Stat(filepath.Join(dir, candidate)); err == nil {
				name = candidate
			}
		}
	}
	if name == "" {
		name = UpdateLogName(time.Now(), version)
		if err := os.WriteFile(filepath.Join(dir, updateLogPointer), []byte(name+"\n"), 0o640); err != nil {
			return nil, err
		}
		PruneUpdateLogs(dir, updateLogKeep)
	}
	file, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		return nil, fmt.Errorf("open update log: %w", err)
	}
	return file, nil
}

// PruneUpdateLogs keeps the newest keep logs (names sort by time).
func PruneUpdateLogs(dir string, keep int) {
	names, _ := filepath.Glob(filepath.Join(dir, "*.log"))
	sort.Strings(names)
	for len(names) > keep {
		_ = os.Remove(names[0])
		names = names[1:]
	}
}
