package connectivity

import (
	"context"
	"testing"
)

func TestOSPackageUpdateRejectsArbitraryActionsBeforeContactingAgent(t *testing.T) {
	manager := &Manager{}
	for _, mode := range []string{"", "dist-upgrade", "--assume-yes", "check;rm -rf /", "full-upgrade && echo x"} {
		if err := manager.StartOSPackageUpdate(context.Background(), mode); err == nil {
			t.Errorf("accepted unsafe update action %q", mode)
		}
	}
}
