package server

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"mupibox/internal/store"
)

func validRFIDPlayerAction(action string) bool {
	return action == "poweroff" || slices.Contains(store.ControlActions, action)
}
func rfidPlayerActionLabel(action string) string {
	switch action {
	case "play_pause":
		return "Steuerung · Play/Pause"
	case "next":
		return "Steuerung · Nächster Titel"
	case "previous":
		return "Steuerung · Vorheriger Titel"
	case "volume_up":
		return "Steuerung · Lauter"
	case "volume_down":
		return "Steuerung · Leiser"
	case "poweroff":
		return "Steuerung · Ausschalten"
	case "restart":
		return "Steuerung · Von vorn beginnen"
	case "forward":
		return "Steuerung · 30 Sekunden vor"
	case "rewind":
		return "Steuerung · 30 Sekunden zurück"
	case "shuffle":
		return "Steuerung · Zufall an/aus"
	case "repeat":
		return "Steuerung · Wiederholen"
	case "stop":
		return "Steuerung · Stopp"
	case "output_switch":
		return "Steuerung · Ausgabe wechseln"
	case "show_address":
		return "Steuerung · Adresse anzeigen"
	default:
		return "Steuerung · " + action
	}
}

func (a *API) executeRFIDPlayerAction(action string) error {
	if action == "poweroff" {
		// Same guarded sound + privileged system-agent path as other power actions.
		return a.idleShutdown(true)
	}
	if !validRFIDPlayerAction(action) {
		return errors.New("invalid RFID player action")
	}
	return a.runInputAction(store.InputAction{Do: action}, "card")
}

// Never replace an on-screen pairing code with an RFID notification.
func (a *API) rfidRewardDisplay(title, message string) {
	if a.haV1CurrentDisplay() != nil {
		return
	}
	a.haV1DisplayMessage(title, message, 5*time.Second)
}

func (a *API) redeemRFIDTimeReward(binding store.RFIDBinding, now time.Time) error {
	if a.Store == nil {
		return errors.New("store unavailable")
	}
	reward, err := a.Store.GetRFIDRewardCard(binding.ID)
	if err != nil {
		return err
	}
	if reward.RedeemedAt != "" {
		a.rfidRewardDisplay("RFID", "Diese Belohnungskarte wurde bereits eingelöst.")
		return store.ErrRFIDRewardConsumed
	}
	if !reward.Enabled {
		return store.ErrRFIDRewardUnavailable
	}
	settings := a.parentalSettings()
	if !settings.Enabled || !settings.DailyLimitsEnabled || settings.DailyLimitsMinutes[parentalWeekdayKey(now)] <= 0 {
		a.rfidRewardDisplay("RFID", "Bonuskarte: Tageslimit ist nicht aktiv.")
		return errors.New("RFID reward requires an active finite daily limit")
	}
	status := a.parentalStatusAt(now)
	// A reward extends only daily listening time, not sleep/night/quiet locks.
	if status.Locked && status.Reason != "daily_limit" {
		a.rfidRewardDisplay("RFID", "Bonuskarte während einer Sperrzeit nicht einlösbar.")
		return fmt.Errorf("RFID reward blocked by %s", status.Reason)
	}
	redeemed, err := a.Store.RedeemRFIDReward(binding.TagUID, now, parentalDayKey(now))
	if err != nil {
		if errors.Is(err, store.ErrRFIDRewardConsumed) {
			a.rfidRewardDisplay("RFID", "Diese Belohnungskarte wurde bereits eingelöst.")
		}
		return err
	}
	a.rfidRewardDisplay("Bonuszeit", fmt.Sprintf("%d Minuten Extra-Hörzeit für heute!", redeemed.Minutes))
	return nil
}

func (a *API) registerRFIDCardRoutes(mux *http.ServeMux) {
	// Existing media binding endpoints remain unchanged. The cards API adds
	// reward creation/edit/rearm and reuses that very same binding table.
	mux.HandleFunc("POST /api/admin/rfid/cards", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		var input struct {
			TagUID     string `json:"tag_uid"`
			TargetType string `json:"target_type"`
			TargetID   string `json:"target_id"`
			Name       string `json:"name"`
			Minutes    int    `json:"minutes"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if strings.TrimSpace(input.TagUID) == "" {
			input.TagUID = a.learnedRFIDTag()
		}
		if strings.TrimSpace(input.TagUID) == "" {
			problem(w, http.StatusBadRequest, errors.New("no RFID card has been scanned"))
			return
		}
		var binding store.RFIDBinding
		var err error
		if input.TargetType == "reward-daily-time" {
			binding, err = a.Store.CreateRFIDRewardBinding("", input.TagUID, input.Name, input.Minutes)
		} else {
			if err = a.validateRFIDCardAssignmentTarget(input.TargetType, input.TargetID); err == nil {
				binding, err = a.Store.CreateRFIDBinding("", input.TagUID, input.TargetType, input.TargetID)
			}
		}
		if err != nil {
			if errors.Is(err, store.ErrRFIDTagAlreadyBound) {
				a.rfidLazyInit().finishLearn()
			}
			rfidBindingProblem(w, err)
			return
		}
		a.rfidLazyInit().finishLearn()
		label, resolvable := a.resolveRFIDBindingLabel(binding)
		view := rfidBindingView{RFIDBinding: binding, TargetLabel: label, Resolvable: resolvable}
		if binding.TargetType == "reward-daily-time" {
			reward, _ := a.Store.GetRFIDRewardCard(binding.ID)
			view.Reward = &reward
			view.TargetLabel = reward.Name
			view.Resolvable = true
		}
		jsonResponse(w, http.StatusCreated, view)
	})
	mux.HandleFunc("PUT /api/admin/rfid/cards/{id}", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		id := r.PathValue("id")
		existing, err := a.Store.GetRFIDBindingByID(id)
		if err != nil {
			problem(w, http.StatusNotFound, err)
			return
		}
		var input struct {
			TargetType string `json:"target_type"`
			TargetID   string `json:"target_id"`
			Name       string `json:"name"`
			Minutes    int    `json:"minutes"`
			Enabled    *bool  `json:"enabled"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if input.TargetType == "" {
			input.TargetType = existing.TargetType
		}
		if input.TargetType == "reward-daily-time" {
			input.TargetID = "daily-time"
		}
		if err := a.validateRFIDCardAssignmentTarget(input.TargetType, input.TargetID); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		enabled := true
		if input.Enabled != nil {
			enabled = *input.Enabled
		}
		binding, err := a.Store.ChangeRFIDCardAction(id, input.TargetType, input.TargetID, input.Name, input.Minutes, enabled)
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		label, resolvable := a.resolveRFIDBindingLabel(binding)
		view := rfidBindingView{RFIDBinding: binding, TargetLabel: label, Resolvable: resolvable}
		if binding.TargetType == "reward-daily-time" {
			reward, err := a.Store.GetRFIDRewardCard(binding.ID)
			if err != nil {
				problem(w, http.StatusInternalServerError, err)
				return
			}
			view.Reward = &reward
			view.TargetLabel = reward.Name
			view.Resolvable = true
		}
		jsonResponse(w, http.StatusOK, view)
	})
	mux.HandleFunc("POST /api/admin/rfid/cards/{id}/rearm", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		card, err := a.Store.RearmRFIDRewardCard(r.PathValue("id"))
		if errors.Is(err, sql.ErrNoRows) {
			problem(w, http.StatusNotFound, err)
			return
		}
		if err != nil {
			log.Printf("rfid reward rearm failed: %v", err)
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, card)
	})
}

// validateRFIDCardAssignmentTarget enforces a single bounded action vocabulary.
func (a *API) validateRFIDCardAssignmentTarget(targetType, targetID string) error {
	if targetType == "reward-daily-time" {
		if targetID != "daily-time" {
			return errors.New("invalid reward target")
		}
		return nil
	}
	if targetType == "player-action" && !validRFIDPlayerAction(targetID) {
		return errors.New("invalid RFID player action")
	}
	if !store.BindableRFIDTargetType(targetType) {
		return errors.New("unsupported RFID target type")
	}
	return a.validateRFIDAssignmentTarget(targetType, targetID)
}
