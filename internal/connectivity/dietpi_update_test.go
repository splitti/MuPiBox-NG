package connectivity

import (
	"context"
	"testing"
)

func TestDietPiUpdateRejectsArbitraryModes(t *testing.T) {
	manager := &Manager{}
	for _, mode := range []string{"", "install --force", "2", "check;sh", "upgrade"} {
		if err := manager.StartDietPiUpdate(context.Background(), mode); err == nil {
			t.Fatalf("accepted unsafe DietPi action %q", mode)
		}
	}
}
