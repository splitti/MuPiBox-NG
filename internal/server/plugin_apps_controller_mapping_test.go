package server

import (
 "strings"
 "testing"
)

// Guard the backwards-compatible browser runner contract: the old B alias
// remains, while full-input games can distinguish the face button and shoulder.
func TestPluginRunnerFullControllerMapping(t *testing.T) {
 for _, part := range []string{
   `sprint:["B","SPRINT"]`,
   `music:["MUSIC"]`,
   `mute:["MUTE"]`,
   `jump:["A"]`,
   `start:["START"]`,
   `emit("controller.connection",{connected,bluetooth:!!now.bluetooth})`,
   `emit("input",{button,action:pressed?"press":"release"})`,
   `if(!previousConnected && Date.now()-lastDisconnectedProbe<400)return`,
   `if(disconnected || document.hidden || !ready || pollBusy)return`,
 } {
   if !strings.Contains(pluginAppRunnerScript, part) {
     t.Fatalf("controller runner missing %s", part)
   }
 }
 if !strings.Contains(pluginAppRunnerScript, `},25);`) {
   t.Fatal("connected gamepad polling must meet native 25ms cadence")
 }
}
