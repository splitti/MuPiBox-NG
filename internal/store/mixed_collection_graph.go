package store

import (
	"encoding/json"
	"fmt"
)

// A limited hierarchy keeps navigation fast on Raspberry Pis and prevents
// accidental recursive collections from locking up the display.
const maxMixedCollectionDepth = 8

func validateMixedCollectionGraph(rows []Row) error {
	mixed := map[string][]string{}
	parents := map[string]string{}
	for _, row := range rows {
		if row.Provider != "mixed-collection" {
			continue
		}
		var members []string
		if err := json.Unmarshal([]byte(row.SourceRef), &members); err != nil {
			continue
		} // checked by ValidateNavigation
		mixed[row.ID] = members
	}
	for parent, members := range mixed {
		for _, member := range members {
			if _, nested := mixed[member]; !nested {
				continue
			}
			if existing := parents[member]; existing != "" && existing != parent {
				return fmt.Errorf("mixed collection %s has multiple parents", member)
			}
			parents[member] = parent
		}
	}
	state := map[string]int{}
	var walk func(string, int) error
	walk = func(id string, depth int) error {
		if state[id] == 1 {
			return fmt.Errorf("mixed collection cycle at %s", id)
		}
		if depth > maxMixedCollectionDepth {
			return fmt.Errorf("mixed collection hierarchy exceeds %d levels", maxMixedCollectionDepth)
		}

		state[id] = 1
		for _, child := range mixed[id] {
			if _, nested := mixed[child]; nested {
				if err := walk(child, depth+1); err != nil {
					return err
				}
			}
		}
		state[id] = 0
		return nil
	}
	for id := range mixed {
		if err := walk(id, 1); err != nil {
			return err
		}
	}
	return nil
}
