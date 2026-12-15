package server

import (
 "testing"
 "time"
)
func TestWeatherSettings(t *testing.T){
 for _,s:=range []weatherSettings{{true,"Berlin","DE"},{true,"46047","DE"},{true,"München, Bayern","DE"}}{if !validWeatherSettings(s){t.Fatal("valid place rejected")}}
 for _,s:=range []weatherSettings{{false,"Berlin","DE"},{true,"https://localhost","DE"},{true,"Berlin","DEU"},{true,"","DE"}}{if validWeatherSettings(s){t.Fatal("invalid place accepted")}}
}
func TestWeatherCacheDate(t *testing.T){
 now:=time.Date(2026,12,15,23,30,0,0,time.UTC)
 v:=weatherResult{Timezone:"Europe/Berlin",Days:[]weatherDay{{Date:"2026-12-16"},{Date:"2026-12-17"},{Date:"2026-12-18"}}}
 if !weatherCurrent(v,now){t.Fatal("location date rejected")}
 v.Days[0].Date="2026-12-15"
 if weatherCurrent(v,now){t.Fatal("old date accepted")}
}
