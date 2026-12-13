package server

import (
	"math"
	"mupibox/internal/store"
)

var equalizerFrequencies = [8]float64{60, 120, 250, 500, 1000, 2000, 4000, 8000}

type equalizerBiquad struct {
	b [3]float64
	a [3]float64
}

// equalizerEffectivePreamp uses a frequency-response estimate to make room for
// the combined eight filters. It never mutates a user's persisted profile.
// A half-decibel safety margin helps, but this is not a true peak limiter.
func equalizerEffectivePreamp(profile store.EqualizerProfile) float64 {
	filters := make([]equalizerBiquad, 0, len(profile.Bands))
	for i, gain := range profile.Bands {
		if math.Abs(gain) <= 1e-9 {
			continue
		}
		w := 2 * math.Pi * equalizerFrequencies[i] / 48000
		cw, sw := math.Cos(w), math.Sin(w)
		a := math.Pow(10, gain/40)
		q := equalizerBiquad{}
		if i != 0 && i != 7 {
			alpha := sw / 2
			q.b = [3]float64{1 + alpha*a, -2 * cw, 1 - alpha*a}
			q.a = [3]float64{1 + alpha/a, -2 * cw, 1 - alpha/a}
		} else {
			alpha := sw * math.Sqrt2 / 2
			root := 2 * math.Sqrt(a) * alpha
			if i == 0 {
				q.b = [3]float64{
					a * ((a + 1) - (a-1)*cw + root),
					2 * a * ((a - 1) - (a+1)*cw),
					a * ((a + 1) - (a-1)*cw - root),
				}
				q.a = [3]float64{
					(a + 1) + (a-1)*cw + root,
					-2 * ((a - 1) + (a+1)*cw),
					(a + 1) + (a-1)*cw - root,
				}
			} else {
				q.b = [3]float64{
					a * ((a + 1) + (a-1)*cw + root),
					-2 * a * ((a - 1) + (a+1)*cw),
					a * ((a + 1) + (a-1)*cw - root),
				}
				q.a = [3]float64{
					(a + 1) - (a-1)*cw + root,
					2 * ((a - 1) - (a+1)*cw),
					(a + 1) - (a-1)*cw - root,
				}
			}
		}
		filters = append(filters, q)
	}
	if len(filters) == 0 {
		return math.Min(profile.Preamp, 0)
	}
	maxDB := 0.0
	for i := 0; i < 256; i++ {
		freq := 20 * math.Pow(1000, float64(i)/255)
		angle := 2 * math.Pi * freq / 48000
		c1, s1 := math.Cos(angle), math.Sin(angle)
		c2, s2 := math.Cos(2*angle), math.Sin(2*angle)
		responseDB := 0.0
		for _, q := range filters {
			n := math.Hypot(q.b[0]+q.b[1]*c1+q.b[2]*c2, q.b[1]*s1+q.b[2]*s2)
			d := math.Hypot(q.a[0]+q.a[1]*c1+q.a[2]*c2, q.a[1]*s1+q.a[2]*s2)
			if n > 0 && d > 0 {
				responseDB += 20 * math.Log10(n/d)
			}
		}
		maxDB = math.Max(maxDB, responseDB)
	}
	required := 0.0
	if maxDB > 0.05 {
		required = math.Ceil((maxDB+0.5)*2) / 2
	}
	return math.Min(profile.Preamp, -required)
}
