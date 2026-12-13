package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"mupibox/internal/providers/audiobookshelf"
)

func (a *API) registerAudiobookshelfCheck(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/audiobookshelf/check", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !a.requireAdminProtected(w, r) {
			return
		}
		if !a.adminAuthenticated(r) || !sameOriginBrowserTerminal(r) {
			problem(w, 403, errors.New("authenticated same-origin Admin required"))
			return
		}
		var in struct {
			ServerURL        string `json:"server_url"`
			Token            string `json:"token"`
			AllowPrivateHTTP bool   `json:"allow_private_http"`
			LibraryID        string `json:"library_id"`
			Page             int    `json:"page"`
		}
		if decode(w, r, &in) != nil || len(in.ServerURL) > 1024 {
			problem(w, 400, errors.New("invalid Audiobookshelf settings"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		c, err := audiobookshelf.New(ctx, in.ServerURL, in.Token, in.AllowPrivateHTTP)
		if err != nil {
			problem(w, 400, err)
			return
		}
		defer c.Close()
		libs, err := c.Libraries(ctx)
		if err != nil {
			problem(w, 502, err)
			return
		}
		out := map[string]any{"libraries": libs, "security_checked": true}
		if in.LibraryID != "" {
			permitted := false
			for _, l := range libs {
				if l.ID == in.LibraryID {
					permitted = true
					break
				}
			}
			if !permitted {
				problem(w, 403, errors.New("library not authorized"))
				return
			}
			page, err := c.Books(ctx, in.LibraryID, in.Page)
			if err != nil {
				problem(w, 502, err)
				return
			}
			out["page"] = page
		}
		// No token, URLs, source paths or raw server response leave this handler.
		jsonResponse(w, 200, out)
	})
}
