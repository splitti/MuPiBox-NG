package server

import (
	"math"
	"strings"
	"sync"
	"time"
)

// maProbeGap is the longest pause between two looks at the player after which
// a new position can still be dated by the look before it.
const maProbeGap = 10 * time.Second

// maPositionClock turns the position Music Assistant reports into the current
// one. MA sends an anchor, "at 0 s at 14:03:10", and renews it only when
// something changes. Read without its time, a playing title seems to stand
// still or to fall back again and again.
//
// The time of the anchor comes from the clock of the MA server. It is used once,
// when the anchor is new. From then on only the clock of this box counts.
type maPositionClock struct {
	mu       sync.Mutex
	valid    bool
	player   string
	media    string
	elapsed  float64
	updated  float64
	playing  bool
	position float64   // at the time "at"
	at       time.Time // of this box
}

// maReportedNumber distinguishes a reported 0 from a missing value.
func maReportedNumber(value any) (float64, bool) {
	v, ok := value.(float64)
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0, false
	}
	return v, true
}

// maPositionAnchor prefers the position of the title. The one of the player
// counts the whole stream, which can span several titles; it is only the
// fallback for servers that do not report a position with the title.
func maPositionAnchor(player map[string]any) (elapsed, updated float64, ok bool) {
	media, _ := player["current_media"].(map[string]any)
	for _, source := range []map[string]any{media, player} {
		if elapsed, ok = maReportedNumber(source["elapsed_time"]); ok {
			updated, _ = maReportedNumber(source["elapsed_time_last_updated"])
			return elapsed, updated, true
		}
	}
	return 0, 0, false
}

func maDuration(player map[string]any) float64 {
	media, _ := player["current_media"].(map[string]any)
	if duration := maNumber(media["duration"]); duration > 0 {
		return duration
	}
	return maNumber(player["media_duration"])
}

// read returns the position of player at now.
func (c *maPositionClock) read(player map[string]any, playing bool, now time.Time) (float64, bool) {
	elapsed, updated, ok := maPositionAnchor(player)
	if !ok {
		return 0, false
	}
	id, media, duration := maText(player["id"]), sendspinMediaIdentity(player), maDuration(player)
	c.mu.Lock()
	defer c.mu.Unlock()
	known := c.valid && c.player == id && now.Sub(c.at) <= maProbeGap
	if known && updated > 0 && c.media == media && c.elapsed == elapsed && c.updated == updated {
		// The same anchor: keep counting, or keep the position reached.
		if c.playing {
			c.position += math.Max(0, now.Sub(c.at).Seconds())
		}
	} else {
		c.position = elapsed
		if playing && updated > 0 {
			age := float64(now.UnixNano())/float64(time.Second) - updated
			// Clocks can differ. An anchor from the future, from before the
			// last look or from beyond the end of the title has a time that
			// does not fit; it then counts from now on.
			fits := age >= 0 && (duration == 0 || elapsed+age <= duration+5) &&
				(!known || age <= now.Sub(c.at).Seconds()+1)
			if fits {
				c.position += age
			}
		}
	}
	if duration > 0 {
		c.position = math.Min(c.position, duration)
	}
	c.valid, c.player, c.media, c.elapsed, c.updated = true, id, media, elapsed, updated
	c.playing, c.at = playing, now
	return c.position, true
}

// noteMusicAssistantPosition replaces the reported position of the player of
// this box by the current one and notes when that was.
func (a *API) noteMusicAssistantPosition(state string, player map[string]any) {
	now := time.Now()
	if position, ok := a.maPosition.read(player, state == "playing", now); ok {
		player["elapsed_time"] = position
		if updated, _ := maReportedNumber(player["elapsed_time_last_updated"]); updated > 0 && state == "playing" {
			player["position_at"] = now
		}
	}
}

// sendspinTiming keeps touch and web player consistent. It returns the position
// at the given time: a cached title goes on playing.
func sendspinTiming(player map[string]any, at time.Time) (position, duration float64) {
	duration = maDuration(player)
	position = maNumber(player["elapsed_time"])
	if read, ok := player["position_at"].(time.Time); ok && strings.EqualFold(maText(player["state"]), "playing") {
		position += math.Max(0, at.Sub(read).Seconds())
	}
	if duration > 0 && position > duration {
		position = duration
	}
	return position, duration
}
