package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrRFIDRewardConsumed    = errors.New("RFID reward already redeemed")
	ErrRFIDRewardUnavailable = errors.New("RFID reward unavailable")
)

type RFIDRewardCard struct {
	BindingID   string `json:"binding_id"`
	Name        string `json:"name"`
	Minutes     int    `json:"minutes"`
	Issuance    int    `json:"issuance"`
	Enabled     bool   `json:"enabled"`
	RedeemedAt  string `json:"redeemed_at,omitempty"`
	RedeemedDay string `json:"redeemed_day,omitempty"`
}

// CreateRFIDRewardBinding inserts the binding and its reward definition atomically.
func (s *Store) CreateRFIDRewardBinding(readerID, rawUID, name string, minutes int) (RFIDBinding, error) {
	uid, err := validateRFIDBindingInput(rawUID, "reward-daily-time", "daily-time")
	if err != nil {
		return RFIDBinding{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 100 || minutes < 1 || minutes > 240 {
		return RFIDBinding{}, errors.New("reward name must be 1..100 characters and minutes 1..240")
	}
	now := time.Now().UTC()
	id := "rfid-" + uid
	tx, err := s.db.Begin()
	if err != nil {
		return RFIDBinding{}, err
	}
	defer tx.Rollback()
	if err := rfidTagFree(tx, uid, ""); err != nil {
		return RFIDBinding{}, err
	}
	_, err = tx.Exec(`INSERT INTO rfid_bindings(id,reader_id,tag_uid,target_type,target_id,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`,
		id, nullableString(readerID), uid, "reward-daily-time", "daily-time", now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return RFIDBinding{}, ErrRFIDTagAlreadyBound
		}
		return RFIDBinding{}, err
	}
	var nextIssue int
	err = tx.QueryRow(`SELECT COALESCE(MAX(issuance),0)+1 FROM rfid_reward_redemptions WHERE reward_id=? OR tag_uid=?`, id, uid).Scan(&nextIssue)
	if err != nil {
		return RFIDBinding{}, err
	}
	_, err = tx.Exec(`INSERT INTO rfid_reward_cards(binding_id,name,minutes,issuance,enabled,created_at,updated_at) VALUES(?,?,?,?,1,?,?)`,
		id, name, minutes, nextIssue, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		return RFIDBinding{}, err
	}
	if err = tx.Commit(); err != nil {
		return RFIDBinding{}, err
	}
	return RFIDBinding{ID: id, ReaderID: readerID, TagUID: uid, TargetType: "reward-daily-time", TargetID: "daily-time", CreatedAt: now, UpdatedAt: now}, nil
}

func (s *Store) GetRFIDRewardCard(id string) (RFIDRewardCard, error) {
	var c RFIDRewardCard
	var enabled int
	var at, day sql.NullString
	err := s.db.QueryRow(`SELECT c.binding_id,c.name,c.minutes,c.issuance,c.enabled,
  (SELECT redeemed_at_utc FROM rfid_reward_redemptions r WHERE r.reward_id=c.binding_id AND r.issuance=c.issuance),
  (SELECT day_key FROM rfid_reward_redemptions r WHERE r.reward_id=c.binding_id AND r.issuance=c.issuance)
  FROM rfid_reward_cards c WHERE c.binding_id=?`, id).Scan(&c.BindingID, &c.Name, &c.Minutes, &c.Issuance, &enabled, &at, &day)
	if err != nil {
		return RFIDRewardCard{}, err
	}
	c.Enabled = enabled != 0
	c.RedeemedAt = at.String
	c.RedeemedDay = day.String
	return c, nil
}

func (s *Store) UpdateRFIDRewardCard(id, name string, minutes int, enabled bool) (RFIDRewardCard, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 100 || minutes < 1 || minutes > 240 {
		return RFIDRewardCard{}, errors.New("invalid reward configuration")
	}
	n, err := s.db.Exec(`UPDATE rfid_reward_cards SET name=?,minutes=?,enabled=?,updated_at=? WHERE binding_id=?`,
		name, minutes, enabled, time.Now().UTC().Format(time.RFC3339Nano), id)
	if err != nil {
		return RFIDRewardCard{}, err
	}
	if affected, _ := n.RowsAffected(); affected == 0 {
		return RFIDRewardCard{}, sql.ErrNoRows
	}
	return s.GetRFIDRewardCard(id)
}

func (s *Store) RearmRFIDRewardCard(id string) (RFIDRewardCard, error) {
	n, err := s.db.Exec(`UPDATE rfid_reward_cards SET issuance=issuance+1,enabled=1,updated_at=? WHERE binding_id=?`,
		time.Now().UTC().Format(time.RFC3339Nano), id)
	if err != nil {
		return RFIDRewardCard{}, err
	}
	if affected, _ := n.RowsAffected(); affected == 0 {
		return RFIDRewardCard{}, sql.ErrNoRows
	}
	return s.GetRFIDRewardCard(id)
}

// RedeemRFIDReward commits the immutable, single-use award before returning
// success. A unique ledger entry prevents retries (including other processes)
// from awarding an issuance twice. No parental runtime JSON is mutated.
func (s *Store) RedeemRFIDReward(rawUID string, at time.Time) (RFIDRewardCard, error) {
	uid, ok := normalizeTagUID(rawUID)
	if !ok {
		return RFIDRewardCard{}, ErrRFIDRewardUnavailable
	}
	tx, err := s.db.Begin()
	if err != nil {
		return RFIDRewardCard{}, err
	}
	defer tx.Rollback()
	var card RFIDRewardCard
	var enabled int
	err = tx.QueryRow(`SELECT c.binding_id,c.name,c.minutes,c.issuance,c.enabled
 FROM rfid_bindings b JOIN rfid_reward_cards c ON b.id=c.binding_id
 WHERE b.tag_uid=? AND b.target_type='reward-daily-time'`, uid).Scan(&card.BindingID, &card.Name, &card.Minutes, &card.Issuance, &enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return RFIDRewardCard{}, ErrRFIDRewardUnavailable
	}
	if err != nil {
		return RFIDRewardCard{}, err
	}
	card.Enabled = enabled != 0
	if !card.Enabled {
		return RFIDRewardCard{}, ErrRFIDRewardUnavailable
	}
	var redeemed string
	err = tx.QueryRow(`SELECT redeemed_at_utc FROM rfid_reward_redemptions WHERE reward_id=? AND issuance=?`, card.BindingID, card.Issuance).Scan(&redeemed)
	if err == nil {
		return RFIDRewardCard{}, ErrRFIDRewardConsumed
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return RFIDRewardCard{}, err
	}
	day := at.Format("2006-01-02")
	utc := at.UTC().Format(time.RFC3339Nano)
	_, err = tx.Exec(`INSERT INTO rfid_reward_redemptions(id,reward_id,tag_uid,issuance,day_key,minutes,redeemed_at_utc)
 VALUES(?,?,?,?,?,?,?)`, fmt.Sprintf("%s-%d", card.BindingID, card.Issuance), card.BindingID, uid, card.Issuance, day, card.Minutes, utc)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return RFIDRewardCard{}, ErrRFIDRewardConsumed
		}
		return RFIDRewardCard{}, err
	}
	if err = tx.Commit(); err != nil {
		return RFIDRewardCard{}, err
	}
	card.RedeemedDay = day
	card.RedeemedAt = utc
	return card, nil
}

// RFIDRewardDailyTotals is the source of truth for all awarded RFID minutes.
// It is read into the parental snapshot, never merged into persisted manual grants.
func (s *Store) RFIDRewardDailyTotals() (map[string]int, error) {
	rows, err := s.db.Query(`SELECT day_key,COALESCE(SUM(minutes),0) FROM rfid_reward_redemptions GROUP BY day_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]int{}
	for rows.Next() {
		var day string
		var minutes int
		if err := rows.Scan(&day, &minutes); err != nil {
			return nil, err
		}
		result[day] = minutes
	}
	return result, rows.Err()
}

// ChangeRFIDCardAction converts a card's purpose without changing its UID.
// The reward metadata and binding stay consistent in one transaction. When
// returning to rewards after an earlier redemption, a fresh issuance is
// chosen so the permanent audit log is never overwritten.
func (s *Store) ChangeRFIDCardAction(id, targetType, targetID, name string, minutes int, enabled bool) (RFIDBinding, error) {
	if !BindableRFIDTargetType(targetType) {
		return RFIDBinding{}, errors.New("invalid RFID card target type")
	}
	if strings.TrimSpace(targetID) == "" {
		return RFIDBinding{}, errors.New("target ID is required")
	}
	if targetType == "reward-daily-time" {
		name = strings.TrimSpace(name)
		if name == "" || len([]rune(name)) > 100 || minutes < 1 || minutes > 240 {
			return RFIDBinding{}, errors.New("invalid reward configuration")
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return RFIDBinding{}, err
	}
	defer tx.Rollback()
	var oldType, uid string
	if err := tx.QueryRow(`SELECT target_type,tag_uid FROM `+rfidAll+` WHERE id=?`, id).Scan(&oldType, &uid); err != nil {
		return RFIDBinding{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if oldType == "reward-daily-time" && targetType != oldType {
		if _, err := tx.Exec(`DELETE FROM rfid_reward_cards WHERE binding_id=?`, id); err != nil {
			return RFIDBinding{}, err
		}
	}
	// The reward refers to the binding, which must be in its table first.
	if _, err := moveRFIDBindingTx(tx, id, "", targetType, targetID); err != nil {
		return RFIDBinding{}, err
	}
	if targetType == "reward-daily-time" {
		if oldType == targetType {
			_, err = tx.Exec(`UPDATE rfid_reward_cards SET name=?,minutes=?,enabled=?,updated_at=? WHERE binding_id=?`, name, minutes, enabled, now, id)
		} else {
			var nextIssue int
			err = tx.QueryRow(`SELECT COALESCE(MAX(issuance),0)+1 FROM rfid_reward_redemptions WHERE reward_id=? OR tag_uid=?`, id, uid).Scan(&nextIssue)
			if err == nil {
				_, err = tx.Exec(`INSERT INTO rfid_reward_cards(binding_id,name,minutes,issuance,enabled,created_at,updated_at)
    VALUES(?,?,?,?,?,?,?)`, id, name, minutes, nextIssue, enabled, now, now)
			}
		}
		if err != nil {
			return RFIDBinding{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return RFIDBinding{}, err
	}
	return s.GetRFIDBindingByID(id)
}
