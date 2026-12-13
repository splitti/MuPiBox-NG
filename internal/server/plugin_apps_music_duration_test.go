package server

import "testing"

// A 118.47-second existing game track requires this narrow increase. The
// shared PipeWire mixer still allows one active loop, packaged audio ≤2MiB,
// and caps decoded PCM to 12MiB at 48kHz mono. It is not unrestricted audio.
func TestPluginAudioBoundedLongOriginalMusic(t *testing.T) {
 const levelSourcePCMBytes = 5686536
 const levelSourceRate = 24000
 seconds := float64(levelSourcePCMBytes)/2/levelSourceRate
 if seconds >= pluginAudioMaxMusicSeconds {
  t.Fatalf("native level track (%.2fs) cannot be faithfully played", seconds)
 }
 if pluginAudioMaxMusicSeconds > 125 {
  t.Fatal("unbounded plugin music duration")
 }
 decodedBytes := pluginAudioMaxMusicSeconds*pluginAudioSampleRate*2
 if decodedBytes > 12<<20 {
  t.Fatalf("decoded 48kHz mono music exceeds 12MiB: %d bytes", decodedBytes)
 }
 if pluginAudioMaxAssetBytes > 2<<20 {
  t.Fatal("short sound effect file limit changed")
 }
 if pluginAudioMaxMusicAssetBytes > 6<<20 {
  t.Fatal("music asset file limit exceeds 6MiB")
 }
 if levelSourcePCMBytes+44 > pluginAudioMaxMusicAssetBytes {
  t.Fatal("lossless native level soundtrack WAV exceeds music limit")
 }
 if levelSourcePCMBytes+44 <= pluginAudioMaxAssetBytes {
  t.Fatal("short effect limit accidentally allows long music WAV")
 }
}
