package server

import (
 "context"
 "os"
 "path/filepath"
 "testing"
 "time"
)

func TestPluginMusicCacheReusesOriginalLoopAndEvictsLeastRecentlyUsed(t *testing.T) {
 dir:=t.TempDir()
 files:=[]string{"level.wav","menu.wav","other.wav"}
 lengths:=[]int{5_700_000,2_800_000,5_700_000} // mono 48kHz decoded sample counts
 for _,name:=range files {
  if err:=os.WriteFile(filepath.Join(dir,name),[]byte("safe audio fixture"),0600);err!=nil{t.Fatal(err)}
 }
 cache:=newBoundedAudioCache(musicCacheBudget,musicCacheSlots)
 calls:=0
 decoder:=func(_ context.Context,file string,music bool)([]int16,error){
  if !music {t.Fatal("preparing music must use the music decoder bound")}
  calls++
  for i,name:=range files {
   if filepath.Base(file)==name {return make([]int16,lengths[i]),nil}
  }
  t.Fatal("unexpected decoded file")
  return nil,nil
 }
 load:=func(i int)[]int16{
  p,err:=cache.loadMusic(context.Background(),"touch:music-test",filepath.Join(dir,files[i]),decoder)
  if err!=nil{t.Fatal(err)}
  return p
 }
 first:=load(0)
 if calls!=1||len(first)!=lengths[0]{t.Fatal("first level track decode failed")}
 if second:=load(0);calls!=1||len(second)!=len(first)||&second[0]!=&first[0] {
  t.Fatal("cache hit decoded again or copied underlying PCM")
 }
 load(1)
 if calls!=2||len(cache.entries)!=2||cache.bytes>musicCacheBudget {
  t.Fatalf("cannot keep both original tracks: calls=%d bytes=%d entries=%d",calls,cache.bytes,len(cache.entries))
 }
 load(2)
 if calls!=3||len(cache.entries)!=2||cache.bytes>musicCacheBudget {
  t.Fatalf("LRU bounds violated: calls=%d bytes=%d entries=%d",calls,cache.bytes,len(cache.entries))
 }
 load(0) // Long level was oldest, must be decoded again after eviction.
 if calls!=4 {t.Fatal("oldest track not evicted")}
 cache.forget("touch:music-test")
 if cache.bytes!=0||len(cache.entries)!=0{t.Fatal("revoked owner retains music cache")}
}

func TestPluginMusicCacheInvalidatesChangedPackageSource(t *testing.T) {
 dir:=t.TempDir()
 path:=filepath.Join(dir,"same.wav")
 if err:=os.WriteFile(path,[]byte("original"),0600);err!=nil{t.Fatal(err)}
 cache:=newBoundedAudioCache(musicCacheBudget,musicCacheSlots)
 calls:=0
 decoder:=func(_ context.Context,_ string,music bool)([]int16,error){
  calls++
  return []int16{100,200,300},nil
 }
 if _,err:=cache.loadMusic(context.Background(),"owner",path,decoder);err!=nil{t.Fatal(err)}
 if _,err:=cache.loadMusic(context.Background(),"owner",path,decoder);err!=nil{t.Fatal(err)}
 if calls!=1{t.Fatal("unmodified source decoded twice")}
 if err:=os.WriteFile(path,[]byte("changed package file"),0600);err!=nil{t.Fatal(err)}
 if err:=os.Chtimes(path,time.Now().Add(time.Second),time.Now().Add(time.Second));err!=nil{t.Fatal(err)}
 if _,err:=cache.loadMusic(context.Background(),"owner",path,decoder);err!=nil{t.Fatal(err)}
 if calls!=2{t.Fatal("modified package audio reused stale PCM")}
}


func TestPluginMusicPausePreservesPositionAndDoesNotCrossOwners(t *testing.T) {
 owner:="touch:notes"
 pcm:=make([]int16,48000)
 for i:=range pcm{pcm[i]=12000}
 p:=&pianoStreamPlayer{pluginMusic:&pluginAudioVoice{
  owner:owner,pcm:pcm,level:0.50,loop:true,expires:time.Now().Add(time.Minute),
 }}
 buffer:=make([]byte,pianoChunkFrames*4)
 p.renderChunk(buffer)
 pos:=p.pluginMusic.position
 if pos==0{t.Fatal("music never advanced")}
 if p.setPluginMusicPaused("touch:another",true){t.Fatal("cross-app pause authorized")}
 if !p.setPluginMusicPaused(owner,true){t.Fatal("authorized pause rejected")}
 for i:=0;i<5;i++{p.renderChunk(buffer)}
 if p.pluginMusic==nil||p.pluginMusic.position!=pos {
  t.Fatal("paused music lost its original PCM position")
 }
 if p.setPluginMusicPaused("touch:another",false){t.Fatal("cross-app resume authorized")}
 if !p.setPluginMusicPaused(owner,false){t.Fatal("authorized resume rejected")}
 p.renderChunk(buffer)
 if p.pluginMusic==nil||p.pluginMusic.position<=pos{t.Fatal("resume did not advance at saved offset")}
 if !p.setPluginMusicPaused(owner,true){t.Fatal("second pause failed")}
 p.stopPluginMusic(owner)
 if p.pluginMusic==nil||p.pluginMusic.paused{t.Fatal("paused stop cannot finish fade-out")}
 for i:=0;i<70&&p.pluginMusic!=nil;i++{p.renderChunk(buffer)}
 if p.pluginMusic!=nil{t.Fatal("paused track did not fade out on stop")}
}


func TestPluginHeldMusicRestoresExactPositionWithOwnerIsolation(t *testing.T) {
 owner:="touch:notes-restore"
 first:=&pluginAudioVoice{owner:owner,pcm:[]int16{100,200,300,400},position:2,
  level:0.37,loop:true,expires:time.Now().Add(time.Minute)}
 p:=&pianoStreamPlayer{pluginMusic:first}
 defer forgetHeldPluginMusic(owner)
 if p.holdPluginMusic("touch:intruder"){t.Fatal("cross-owner hold permitted")}
 if !p.holdPluginMusic(owner){t.Fatal("owner could not hold current level")}
 if p.pluginMusic!=nil{t.Fatal("music continued during title switch")}
 if p.restorePluginMusic("touch:intruder"){t.Fatal("cross-owner restore permitted")}
 // Replaying title music temporarily replaces the previous loop.
 menu:=&pluginAudioVoice{owner:owner,pcm:[]int16{1,2,3},position:1,
  level:0.20,loop:true,expires:time.Now().Add(time.Minute)}
 p.pluginMusic=menu
 if !p.restorePluginMusic(owner){t.Fatal("owner could not restore held level")}
 if p.pluginMusic!=first||p.pluginMusic.position!=2||p.pluginMusic.level!=0.37 {
  t.Fatal("restored music did not retain original frame/gain")
 }
 if p.restorePluginMusic(owner){t.Fatal("held voice replayed twice")}
 other:=&pluginAudioVoice{owner:"touch:another",pcm:[]int16{1,2,3},loop:true,
  expires:time.Now().Add(time.Minute)}
 if !p.holdPluginMusic(owner){t.Fatal("second hold failed")}
 p.pluginMusic=other
 if p.restorePluginMusic(owner){t.Fatal("restore preempted another app audio")}
 forgetHeldPluginMusic(owner)
}

func TestPluginHeldMusicExpiresAndIsDiscarded(t *testing.T) {
 owner:="touch:expired-voice"
 p:=&pianoStreamPlayer{pluginMusic:&pluginAudioVoice{
  owner:owner,pcm:[]int16{1,2},loop:true,expires:time.Now().Add(-time.Second),
 }}
 defer forgetHeldPluginMusic(owner)
 if !p.holdPluginMusic(owner){t.Fatal("hold of inactive voice unexpectedly refused")}
 if p.restorePluginMusic(owner){t.Fatal("expired PCM voice restored")}
 heldPluginMusic.mu.Lock()
 defer heldPluginMusic.mu.Unlock()
 if heldPluginMusic.voice!=nil||heldPluginMusic.owner!="" {
  t.Fatal("expired voice retained private memory")
 }
}


func TestPluginNonLoopingVictoryThemeEndsWithoutRepeating(t *testing.T) {
 owner:="touch:one-shot"
 pcm:=[]int16{1000,2000,3000,4000}
 p:=&pianoStreamPlayer{pluginMusic:&pluginAudioVoice{
  owner:owner,pcm:pcm,level:0.50,loop:false,expires:time.Now().Add(time.Minute),
 }}
 p.pluginMusic.gain=1
 for i:=0;i<len(pcm);i++ {
  got:=p.pluginMusic.next()
  if got==0 {t.Fatalf("premature silence on frame %d",i)}
 }
 if p.pluginMusic.active(){t.Fatal("one-shot victory recording still active at end")}
 for i:=0;i<5;i++ {
  if p.pluginMusic.next()!=0 {t.Fatal("one-shot rewound or looped")}
 }
 p.mixPluginAudio()
 if p.pluginMusic!=nil {t.Fatal("finished one-shot retained an active voice")}
}
