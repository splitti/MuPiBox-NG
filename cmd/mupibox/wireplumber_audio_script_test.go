package main

import (
    "os"
    "os/exec"
    "path/filepath"
    "strings"
    "testing"
)

func TestWirePlumberRecoveryAcrossSoundcards(t *testing.T) {
    if testing.Short() { t.Skip("hardware-free audio recovery integration test") }
    for _, name := range []string{"bash", "python3"} {
        if _, err := exec.LookPath(name); err != nil { t.Skipf("%s unavailable: %v", name, err) }
    }
    script := filepath.Join("..", "..", "scripts", "test-wireplumber-audio.sh")
    cmd := exec.Command("bash", script)
    cmd.Env = os.Environ()
    output, err := cmd.CombinedOutput()
    if err != nil { t.Fatalf("WirePlumber recovery regression checks: %v\n%s", err, output) }
    if !strings.Contains(string(output), "regression tests passed") {
        t.Fatalf("unexpected recovery regression output: %s", output)
    }
}
