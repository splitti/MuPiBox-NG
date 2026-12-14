package systemtime

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	ZoneInfoRoot  = "/usr/share/zoneinfo"
	ZoneTabPath   = "/usr/share/zoneinfo/zone.tab"
	LocaltimePath = "/etc/localtime"
	TimezonePath  = "/etc/timezone"
)

var timezoneName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*(?:/[A-Za-z0-9][A-Za-z0-9._+-]*)*$`)

func validName(name string) bool {
	name = strings.TrimSpace(name)
	return name != "" && timezoneName.MatchString(name)
}

func Validate(name string) error {
	return ValidateAt(ZoneInfoRoot, name)
}

func ValidateAt(root, name string) error {
	name = strings.TrimSpace(name)
	if !validName(name) {
		return errors.New("invalid timezone")
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer dir.Close()
	// Permit zone aliases within the trusted zoneinfo tree, not aliases
	// that resolve outside it. Require a regular file.
	local, err := filepath.Localize(name)
	if err != nil {
		return errors.New("invalid timezone")
	}
	info, err := dir.Stat(local)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("unknown timezone %q", name)
	}
	return nil
}

func Current() (string, error) {
	return CurrentAt(LocaltimePath, TimezonePath)
}

func CurrentAt(localtimePath, timezonePath string) (string, error) {
	if link, err := os.Readlink(localtimePath); err == nil {
		const marker = "/zoneinfo/"
		if index := strings.LastIndex(filepath.ToSlash(link), marker); index >= 0 {
			name := strings.TrimPrefix(filepath.ToSlash(link)[index:], marker)
			if validName(name) {
				return name, nil
			}
		}
	}
	if raw, err := os.ReadFile(timezonePath); err == nil {
		if name := strings.TrimSpace(string(raw)); validName(name) {
			return name, nil
		}
	}
	return "", errors.New("unable to determine current timezone")
}

func List() ([]string, error) {
	return ListFromZoneTab(ZoneTabPath)
}

func ListFromZoneTab(path string) ([]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	seen := map[string]bool{"Etc/UTC": true}
	zones := []string{"Etc/UTC"}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "	")
		if len(fields) < 3 {
			continue
		}
		name := strings.TrimSpace(fields[2])
		if !validName(name) || seen[name] {
			continue
		}
		seen[name] = true
		zones = append(zones, name)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	sort.Strings(zones)
	return zones, nil
}

func LocalTimeISO(name string) (string, error) {
	location, err := time.LoadLocation(name)
	if err != nil {
		return "", err
	}
	return time.Now().In(location).Format(time.RFC3339), nil
}
