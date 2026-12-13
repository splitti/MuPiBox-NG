package store

// PhotoBudget stores independent gallery viewing time, not screensaver time.
// Zero minutes on a weekday means unlimited. Independent is opt-in.
type PhotoBudget struct {
	Shared      bool             `json:"shared,omitempty"`
	Independent bool             `json:"independent,omitempty"`
	Limits      map[string]int   `json:"limits,omitempty"`
	Seconds     map[string]int64 `json:"seconds,omitempty"`
	Extensions  map[string]int   `json:"extensions,omitempty"`
	Free        map[string]bool  `json:"free,omitempty"`
}

func (p PhotoBudget) Clone() PhotoBudget {
	out := PhotoBudget{Shared: p.Shared && !p.Independent, Independent: p.Independent, Limits: map[string]int{}, Seconds: map[string]int64{}, Extensions: map[string]int{}, Free: map[string]bool{}}
	for k, v := range p.Limits {
		out.Limits[k] = v
	}
	for k, v := range p.Seconds {
		out.Seconds[k] = v
	}
	for k, v := range p.Extensions {
		out.Extensions[k] = v
	}
	for k, v := range p.Free {
		out.Free[k] = v
	}
	return out
}
func (p PhotoBudget) Trim(keepFrom string) PhotoBudget {
	for d := range p.Seconds {
		if d < keepFrom {
			delete(p.Seconds, d)
		}
	}
	for d := range p.Extensions {
		if d < keepFrom {
			delete(p.Extensions, d)
		}
	}
	for d := range p.Free {
		if d < keepFrom {
			delete(p.Free, d)
		}
	}
	return p
}
