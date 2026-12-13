package store

// TileBudget is a daily quota for one stable provider media identity.
// Only the current day's usage and exceptions are kept.
type TileBudget struct {
	Kind      string `json:"kind"`
	Ref       string `json:"ref"`
	Title     string `json:"title"`
	Minutes   int    `json:"minutes"`
	Day       string `json:"day,omitempty"`
	Used      int64  `json:"used,omitempty"`
	Extension int    `json:"extension,omitempty"`
	WarnedFor int    `json:"warned_for,omitempty"`
	Free      bool   `json:"free,omitempty"`
}

func CloneTileBudgets(in map[string]TileBudget) map[string]TileBudget {
	out := make(map[string]TileBudget, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
