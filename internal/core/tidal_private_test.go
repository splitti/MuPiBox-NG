package core

import (
	"encoding/json"
	"testing"
)

func TestRemovedProviderCannotBeActivatedViaJSON(t *testing.T) {
	c, _, _ := setup(t)
	var cmd Command
	if err := json.Unmarshal([]byte(`{"action":"tidal","trusted_tidal":true,"stream_url":"https://example.invalid/stream/1","track_id":"1"}`), &cmd); err != nil {
		t.Fatal(err)
	}
	if err := c.Execute(cmd); err == nil {
		t.Fatal("removed provider accepted")
	}
}
