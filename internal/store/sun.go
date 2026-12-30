package store

import (
	"math"
	"time"
)

// SunMinutes gives sunrise and sunset at the place on the day of now, as
// minutes of that day in the zone of now. ok is false when the sun does not
// both rise and set on that day. It is worked out on the box with the sunrise
// equation (mean anomaly and equation of the centre after Meeus, -0.833
// degrees for refraction and the size of the sun), good to a few minutes.
//
// Ported from the predecessor's night-dim.ts (same project, MIT).
func SunMinutes(place NightPlace, now time.Time) (sunrise, sunset int, ok bool) {
	const rad = math.Pi / 180
	const unixEpoch, j2000 = 2440587.5, 2451545.0
	year, month, day := now.Date()
	noon := time.Date(year, month, day, 12, 0, 0, 0, time.UTC)
	n := math.Round(float64(noon.Unix())/86400 + unixEpoch - j2000)
	meanNoon := n - place.Longitude/360
	anomaly := math.Mod(357.5291+0.98560028*meanNoon, 360)
	centre := 1.9148*math.Sin(anomaly*rad) + 0.02*math.Sin(2*anomaly*rad) + 0.0003*math.Sin(3*anomaly*rad)
	longitude := math.Mod(anomaly+centre+180+102.9372, 360)
	transit := j2000 + meanNoon + 0.0053*math.Sin(anomaly*rad) - 0.0069*math.Sin(2*longitude*rad)
	declination := math.Asin(math.Sin(longitude*rad) * math.Sin(23.4397*rad))
	hour := (math.Sin(-0.833*rad) - math.Sin(place.Latitude*rad)*math.Sin(declination)) /
		(math.Cos(place.Latitude*rad) * math.Cos(declination))
	if !(hour >= -1 && hour <= 1) {
		return 0, 0, false
	}
	half := math.Acos(hour) / (2 * math.Pi)
	minutes := func(julian float64) int {
		at := time.Unix(int64(math.Round((julian-unixEpoch)*86400)), 0).In(now.Location())
		return at.Hour()*60 + at.Minute()
	}
	return minutes(transit - half), minutes(transit + half), true
}
