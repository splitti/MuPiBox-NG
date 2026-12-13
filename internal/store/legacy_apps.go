package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// LegacyAppSelection is read before normalization drops the old Lost Notes
// ID. It is migration-only; the old service flags are never new UI controls.
type LegacyAppSelection struct {
	Pending bool
	IDs     []string
}

const legacyAppsMigrationKey = "migration.community-kids-apps.v1"

func (s *Store) LegacyAppSelection() (LegacyAppSelection, error) {
	var marker string
	err := s.db.QueryRow("SELECT value FROM settings WHERE key=?", legacyAppsMigrationKey).Scan(&marker)
	if err == nil {
		return LegacyAppSelection{}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return LegacyAppSelection{}, err
	}
	var raw string
	if err = s.db.QueryRow("SELECT value FROM settings WHERE key='box.settings'").Scan(&raw); err != nil {
		return LegacyAppSelection{}, err
	}
	var cfg BoxSettings
	if err = json.Unmarshal([]byte(raw), &cfg); err != nil {
		return LegacyAppSelection{}, err
	}
	out := LegacyAppSelection{Pending: true}
	if cfg.Services.Games.Enabled {
		games := cfg.Services.Games.AllowedGames
		if games == nil {
			games = []string{"memory"}
		}
		for _, id := range games {
			switch id {
			case "memory":
				out.IDs = append(out.IDs, "official.klang-memory")
			case "cover-memory":
				out.IDs = append(out.IDs, "official.cover-memory")
			case "mupi":
				out.IDs = append(out.IDs, "official.mupi-lost-notes")
			}
		}
	}
	if cfg.Services.Piano.Enabled {
		out.IDs = append(out.IDs, "community.mupi-klavier")
	}
	if cfg.Services.ColoringBook.Enabled {
		out.IDs = append(out.IDs, "official.mupi-malbuch")
	}
	return out, nil
}

// Atomic DB completion: preserve unknown settings, remove only the retired
// provider rows and preserve the category labels/order and unrelated data.
func (s *Store) CompleteLegacyAppMigration(enableCommunity bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var raw string
	if err = tx.QueryRow("SELECT value FROM settings WHERE key='box.settings'").Scan(&raw); err != nil {
		return err
	}
	var doc map[string]json.RawMessage
	if err = json.Unmarshal([]byte(raw), &doc); err != nil {
		return err
	}
	var services map[string]json.RawMessage
	if err = json.Unmarshal(doc["services"], &services); err != nil {
		return err
	}
	if services == nil {
		services = map[string]json.RawMessage{}
	}
	services["games"] = json.RawMessage(`{"enabled":false,"allowed_games":[]}`)
	services["piano"] = json.RawMessage(`{"enabled":false}`)
	services["coloring_book"] = json.RawMessage(`{"enabled":false}`)
	if enableCommunity {
		services["community_apps"] = json.RawMessage(`{"enabled":true}`)
	}
	doc["services"], err = json.Marshal(services)
	if err != nil {
		return err
	}
	if p := doc["parental_control"]; len(p) > 0 {
		var parental map[string]json.RawMessage
		if err = json.Unmarshal(p, &parental); err != nil {
			return err
		}
		if list := parental["game_unrestricted_apps"]; len(list) > 0 {
			var ids []string
			if err = json.Unmarshal(list, &ids); err != nil {
				return err
			}
			seen := map[string]bool{}
			next := []string{}
			for _, id := range ids {
				switch id {
				case "builtin.memory":
					id = "official.klang-memory"
				case "builtin.cover-memory":
					id = "official.cover-memory"
				case "builtin.mupi":
					id = "official.mupi-lost-notes"
				}
				if !seen[id] {
					seen[id] = true
					next = append(next, id)
				}
			}
			parental["game_unrestricted_apps"], err = json.Marshal(next)
			if err != nil {
				return err
			}
		}
		doc["parental_control"], err = json.Marshal(parental)
		if err != nil {
			return err
		}
	}
	rawNext, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	// Legacy launchers are not playable or valid mixed-collection members.
	// Never delete a whole category: CommunityHome reuses its label/order.
	if _, err = tx.Exec("DELETE FROM navigation_nodes WHERE node_type='row' AND provider IN ('games','piano','coloring-book')"); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = tx.Exec("UPDATE settings SET value=?,updated_at=? WHERE key='box.settings'", string(rawNext), now); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO settings(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO NOTHING", legacyAppsMigrationKey, "1", now); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.invalidateBoxSettingsCache()
	return nil
}
