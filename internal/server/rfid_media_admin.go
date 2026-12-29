package server

import (
	"database/sql"
	"encoding/csv"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"mupibox/internal/store"
)

// A card's own picture, the flex card and the card table (CSV).

const (
	maxRFIDImportBytes = 256 << 10
	maxRFIDImportLines = 500
)

var rfidTableHead = []string{"UID", "Titel", "Art", "Adresse"}

func (a *API) registerRFIDMediaRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/rfid/cards/{id}/image", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		contentType, data, err := a.Store.RFIDImage(r.PathValue("id"))
		if err != nil {
			problem(w, http.StatusNotFound, errors.New("this card has no picture"))
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(data)
	})
	mux.HandleFunc("POST /api/admin/rfid/cards/{id}/image", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		data, contentType, err := readUserMediaArtworkUpload(w, r)
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		err = a.Store.SetRFIDImage(r.PathValue("id"), contentType, data)
		if errors.Is(err, sql.ErrNoRows) {
			problem(w, http.StatusNotFound, err)
			return
		}
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("DELETE /api/admin/rfid/cards/{id}/image", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		if err := a.Store.DeleteRFIDImage(r.PathValue("id")); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]bool{"ok": true})
	})
	// The flex card gets another medium without being put on the reader.
	mux.HandleFunc("PUT /api/admin/rfid/flex", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		var input struct {
			ID string `json:"id"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if err := a.Store.SetRFIDFlexTag(input.ID); err != nil {
			problem(w, http.StatusNotFound, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /api/admin/rfid/flex/assign", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		var input struct {
			TargetType string `json:"target_type"`
			TargetID   string `json:"target_id"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		uid, err := a.Store.RFIDFlexTag()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		binding, found, err := a.Store.GetRFIDBindingByTagUID(uid)
		if uid == "" || err != nil || !found || binding.TargetType == "reward-daily-time" {
			problem(w, http.StatusConflict, errors.New("there is no flex card"))
			return
		}
		if input.TargetType == "reward-daily-time" {
			problem(w, http.StatusBadRequest, errors.New("unsupported RFID target type"))
			return
		}
		if err := a.validateRFIDCardAssignmentTarget(input.TargetType, input.TargetID); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if _, err := a.Store.UpdateRFIDBinding(binding.ID, input.TargetType, input.TargetID); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]string{"tag_uid": uid})
	})
	mux.HandleFunc("GET /api/admin/rfid/export", a.exportRFIDCards)
	mux.HandleFunc("POST /api/admin/rfid/import", a.importRFIDCards)
}

// decorateRFIDViews adds what the card list shows beside the medium.
func (a *API) decorateRFIDViews(views []rfidBindingView) {
	images, _ := a.Store.RFIDImageTags()
	dots, _ := a.Store.RFIDOLEDImageTags()
	flex, _ := a.Store.RFIDFlexTag()
	for i := range views {
		views[i].HasImage = images[views[i].TagUID]
		views[i].HasOLED = dots[views[i].TagUID]
		views[i].Flex = flex != "" && views[i].TagUID == flex
		if views[i].TargetType == artistTargetType {
			if albums := a.artistAlbums(views[i].TargetID); len(albums) > 0 {
				views[i].Albums, views[i].Album = albums, albums[a.chosenAlbum(views[i].TagUID, albums)].ID
			}
		}
	}
}

// csvCell keeps a spreadsheet from reading a name as a formula.
func csvCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func csvPlain(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 1 && s[0] == '\'' && strings.ContainsRune("=+-@", rune(s[1])) {
		return s[1:]
	}
	return s
}

func plainUID(uid string) string {
	return strings.ToUpper(strings.NewReplacer(":", "", "-", "", " ", "").Replace(uid))
}

// colonUID keeps a spreadsheet from reading "12E4" as a number.
func colonUID(uid string) string {
	var parts []string
	for len(uid) > 2 {
		parts, uid = append(parts, uid[:2]), uid[2:]
	}
	return strings.Join(append(parts, uid), ":")
}

func (a *API) exportRFIDCards(w http.ResponseWriter, r *http.Request) {
	if a.Store == nil {
		problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
		return
	}
	bindings, err := a.Store.ListRFIDBindings()
	if err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="mupibox-cards.csv"`)
	// The mark tells Excel that this is UTF-8.
	_, _ = io.WriteString(w, "\ufeff")
	out := csv.NewWriter(w)
	out.Comma = ';'
	_ = out.Write(rfidTableHead)
	for _, b := range bindings {
		if b.TargetType == "reward-daily-time" {
			continue
		}
		label, _ := a.resolveRFIDBindingLabel(b)
		kind, address := a.portableRFIDTarget(b)
		_ = out.Write([]string{colonUID(b.TagUID), csvCell(label), kind, csvCell(address)})
	}
	out.Flush()
}

// parseRFIDTable reads the table with ";", "," or tabs. It reports the lines
// that cannot be played here instead of importing them.
func (a *API) parseRFIDTable(text string) (list []store.RFIDImport, rejected []string, err error) {
	bindings, err := a.Store.ListRFIDBindings()
	if err != nil {
		return nil, nil, err
	}
	known := map[string]store.RFIDBinding{}
	for _, b := range bindings {
		known[b.TagUID] = b
	}
	text = strings.TrimPrefix(text, "\ufeff")
	if !utf8.ValidString(text) {
		return nil, nil, errors.New("the table is not UTF-8")
	}
	head, _, _ := strings.Cut(text, "\n")
	in := csv.NewReader(strings.NewReader(text))
	in.FieldsPerRecord = -1
	for _, comma := range []rune{';', '\t', ','} {
		if strings.ContainsRune(head, comma) {
			in.Comma = comma
			break
		}
	}
	records, err := in.ReadAll()
	if err != nil {
		return nil, nil, errors.New("the table cannot be read")
	}
	if len(records) == 0 {
		return nil, nil, errors.New("the table is empty")
	}
	if len(records) > maxRFIDImportLines+1 {
		return nil, nil, errors.New("the table has more than 500 cards")
	}
	column := func(names ...string) int {
		return slices.IndexFunc(records[0], func(h string) bool {
			return slices.Contains(names, strings.ToLower(strings.TrimSpace(h)))
		})
	}
	uid, kind, address := column("uid"), column("art", "type"), column("adresse", "address")
	if uid < 0 || kind < 0 || address < 0 {
		return nil, nil, errors.New("the columns UID, Art and Adresse are needed")
	}
	seen := map[string]bool{}
	for n, record := range records[1:] {
		cell := func(i int) string {
			if i < len(record) {
				return csvPlain(record[i])
			}
			return ""
		}
		card := store.RFIDImport{TagUID: cell(uid), TargetType: cell(kind), TargetID: cell(address)}
		if card == (store.RFIDImport{}) {
			continue
		}
		plain := plainUID(card.TagUID)
		bad := plain == "" || len(plain) > 40 || seen[plain] ||
			strings.IndexFunc(plain, func(r rune) bool { return (r < '0' || r > '9') && (r < 'A' || r > 'F') }) >= 0 ||
			card.TargetType == "reward-daily-time" || card.TargetID == ""
		if !bad {
			var found bool
			card.TargetType, card.TargetID, found = a.localRFIDTarget(card.TargetType, card.TargetID, known[plain])
			bad = !found
		}
		if bad {
			rejected = append(rejected, strconv.Itoa(n+2))
			continue
		}
		seen[plain] = true
		list = append(list, card)
	}
	return list, rejected, nil
}

// importRFIDCards shows what the table would do and does it with apply.
func (a *API) importRFIDCards(w http.ResponseWriter, r *http.Request) {
	if a.Store == nil {
		problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
		return
	}
	// Not a type a foreign page may send without asking first.
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "text/csv") {
		problem(w, http.StatusUnsupportedMediaType, errors.New("Content-Type must be text/csv"))
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRFIDImportBytes))
	if err != nil {
		problem(w, http.StatusBadRequest, errors.New("the table is too large"))
		return
	}
	list, rejected, err := a.parseRFIDTable(string(raw))
	if err != nil {
		problem(w, http.StatusBadRequest, err)
		return
	}
	bindings, err := a.Store.ListRFIDBindings()
	if err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	known := map[string]store.RFIDBinding{}
	for _, b := range bindings {
		known[b.TagUID] = b
	}
	var added, changed, skipped int
	if r.URL.Query().Get("apply") == "1" {
		added, changed, skipped, err = a.Store.ImportRFIDBindings(list)
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
	} else {
		for _, card := range list {
			old, ok := known[plainUID(card.TagUID)]
			switch {
			case !ok:
				added++
			case old.TargetType == "reward-daily-time" || old.TargetType == card.TargetType && old.TargetID == card.TargetID:
				skipped++
			default:
				changed++
			}
		}
	}
	jsonResponse(w, http.StatusOK, map[string]any{"added": added, "changed": changed, "unchanged": skipped, "rejected_lines": rejected})
}
