package updater

import "testing"

// A private build sits between the test version it is made from and the next.
func TestPrivateBuildVersionOrder(t *testing.T) {
	order := []string{"1.1.3-test.2", "1.2.0-test.2", "1.2.0-test.20", "1.2.0-test.20.tidal.1", "1.2.0-test.20.tidal.2", "1.2.0-test.22", "1.2.0"}
	for i := 1; i < len(order); i++ {
		if CompareVersions(order[i-1], order[i]) != -1 || CompareVersions(order[i], order[i-1]) != 1 {
			t.Errorf("%s is not older than %s", order[i-1], order[i])
		}
	}
}
