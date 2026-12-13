"use strict";
const test=require("node:test");
const assert=require("node:assert/strict");
const fs=require("node:fs");
const path=require("node:path");
const source=fs.readFileSync(path.resolve(__dirname,"../../ui/qtquick/App.qml"),"utf8");
const admin=fs.readFileSync(path.resolve(__dirname,"../static/admin/index.html"),"utf8");
test("Community apps have no native games dependency",()=>{
 assert.doesNotMatch(source,/gamesMenuAvailable|gamesMemoryAllowed|gamesCoverMemoryAllowed|Games\.GamesMenu|coverMemoryLoader/);
 assert.match(source,/function launchTouchPluginFromElsewhere/);
 assert.match(source,/function pluginHomeCategories/);
});
test("settings refresh no longer closes a running app based on a native provider",()=>{
 assert.doesNotMatch(source,/MUPIBOX_GAMES_VIEW_CLOSED|data\.games\b/);
 assert.match(source,/if \(root\.pluginActive\(\) && root\.activeTouchPlugin\.id\) \{/);
});
test("retired Provider fields have been removed from admin",()=>{
 for(const field of ["games_enabled","games_allow_memory","games_allow_cover_memory","piano_enabled","coloring_book_enabled"]){
  assert.ok(!admin.includes('name="'+field+'"'),field);
 }
});
