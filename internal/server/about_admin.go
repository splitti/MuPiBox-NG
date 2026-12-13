package server

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func (a *API) registerAboutRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/about", a.aboutInfo)
}

func legalDocument(name string) (string, error) {
	roots := []string{}
	if root := strings.TrimSpace(os.Getenv("MUPIBOX_LEGAL_ROOT")); root != "" {
		roots = append(roots, root)
	}
	roots = append(roots, "/opt/mupibox-release/current", "/opt/mupibox-ng", ".")
	var lastErr error
	for _, root := range roots {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err == nil {
			return string(data), nil
		}
		lastErr = err
	}
	return "", fmt.Errorf("read %s: %w", name, lastErr)
}

func legalLicenseTexts() (map[string]string, error) {
	roots := []string{}
	if root := strings.TrimSpace(os.Getenv("MUPIBOX_LEGAL_ROOT")); root != "" {
		roots = append(roots, root)
	}
	roots = append(roots, "/opt/mupibox-release/current", "/opt/mupibox-ng", ".")
	for _, root := range roots {
		dir := filepath.Join(root, "LICENSES")
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasSuffix(strings.ToLower(entry.Name()), ".txt") {
				names = append(names, entry.Name())
			}
		}
		sort.Strings(names)
		out := make(map[string]string, len(names))
		for _, name := range names {
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				return nil, fmt.Errorf("read license text %s: %w", name, err)
			}
			out[name] = string(data)
		}
		return out, nil
	}
	return map[string]string{}, nil
}

// licenseDisplayName derives the title from the license shipped with this build.
func licenseDisplayName(text string) string {
	title, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	title = strings.TrimSpace(strings.TrimLeft(title, "#"))
	if title == "" {
		return "See LICENSE"
	}
	return title
}

func (a *API) aboutInfo(w http.ResponseWriter, r *http.Request) {
	licenseText, err := legalDocument("LICENSE")
	if err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	notice, err := legalDocument("NOTICE")
	if err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	thirdParty, err := legalDocument("THIRD_PARTY_NOTICES.txt")
	if err != nil {
		// Source checkouts keep the authoring file as Markdown, while runtime
		// payloads deliberately ship no repository Markdown.
		thirdParty, err = legalDocument("THIRD_PARTY_NOTICES.md")
	}
	if err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	licenseTexts, err := legalLicenseTexts()
	if err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{
		"product":             "MuPiBox NG",
		"version":             a.Version,
		"license_name":        licenseDisplayName(licenseText),
		"website":             "https://mupibox.de",
		"license":             licenseText,
		"notice":              notice,
		"third_party_notices": thirdParty,
		"license_texts":       licenseTexts,
		"notification_sounds": append([]notificationSoundTemplate(nil), notificationTemplates...),
	})
}
