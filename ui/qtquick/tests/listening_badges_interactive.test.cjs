const {test}=require("node:test");
const assert=require("node:assert/strict");
const fs=require("node:fs");
const vm=require("node:vm");
const path=require("node:path");
const qml=fs.readFileSync(path.join(__dirname,"..","App.qml"),"utf8");

function method(name){
 const start=qml.indexOf("    function "+name+"(");
 assert.ok(start>=0,name+" missing");
 const end=qml.indexOf("\n    }",start);
 assert.ok(end>=0,name+" unterminated");
 return qml.slice(start,end+6);
}
test("all eleven listening badges are operable under default All filter, but not shown on artist/series browse cards",()=>{
 assert.match(qml,/property string listeningFilter: "all"/);
 const blocks=qml.match(/ListeningBadge\s*\{[\s\S]*?onActivated: root\.openListeningStatusMenu\((?:mediaData|itemData)\)/g)||[];
 assert.equal(blocks.length,11);
 for(const block of blocks){
  const arg=block.includes("openListeningStatusMenu(itemData)")?"itemData":"mediaData";
  assert.ok(block.includes("enabledBySettings: root.showListeningBadges && root.canTrackListening("+arg+")"));
  assert.ok(block.includes("editMode: root.canTrackListening("+arg+")"));
  assert.doesNotMatch(block,/root\.listeningFilter === "unheard"/);
 }
});
test("unknown badge only opens menu for an actual playable audiobook; artist tile never opens status menu",()=>{
 const root={listeningMenuItem:null,
   favoriteSnapshot:item=>item,
 };
 const sandbox={root};
 root.canTrackListening=vm.runInNewContext("("+method("canTrackListening")+")",sandbox);
 root.openListeningStatusMenu=vm.runInNewContext("("+method("openListeningStatusMenu")+")",sandbox);
 const artist={title:"Benjamin Blümchen",browse_target:{provider:"spotify",type:"artist",id:"author"}};
 const album={title:"Benjamin Blümchen 01",playback_target:{provider:"spotify",type:"spotify-album",uri:"spotify:album:1"}};
 assert.equal(root.canTrackListening(artist),false);
 root.openListeningStatusMenu(artist);
 assert.equal(root.listeningMenuItem,null);
 assert.equal(root.canTrackListening(album),true);
 root.openListeningStatusMenu(album);
 assert.equal(root.listeningMenuItem,album);
});
