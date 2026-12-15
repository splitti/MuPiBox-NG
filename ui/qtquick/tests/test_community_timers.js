"use strict";
const assert=require("node:assert/strict");
const fs=require("node:fs");
const path=require("node:path");
const qml=fs.readFileSync(path.join(__dirname,"../App.qml"),"utf8");
const begin=qml.indexOf("    function claimCommunityTimer()");
const end=qml.indexOf("    property string lastTouchPluginDenial:",begin);
assert(begin>=0&&end>begin);
const app={id:"community.timerfixture",runtime:"web",name:"Clock"};
function fixture(){
 const requests=[],opened=[],notified=[],exits=[];
 const switcher={opened:false,busy:false};
 const loader={item:{notifyTimer(slot){notified.push(slot)}}};
 const root={startupAutostartChecked:true,startupAutostartLoading:false,communityTimerClaimPending:false,
 rfidAppClaimPending:false,standbyBlack:false,profileSwitcherVisible:true,touchPlugins:[],
 activeTouchPlugin:{},gamesView:false,wakeDisplay(){},
 requestJson(method,url,payload,ok,fail){assert.equal(method,"POST");assert.equal(url,"/api/plugin-apps/touch/timer-launch");requests.push({ok,fail})},
 pluginActive(){return this.gamesView},exitTouchPlugin(reason){exits.push(reason);this.gamesView=false},
 launchTouchPluginFromElsewhere(app){opened.push(app);this.activeTouchPlugin=app;this.gamesView=true}};
 root.claimCommunityTimer=new Function("root","communityWebLoader","profileSwitcher",qml.slice(begin,end)+"\nreturn claimCommunityTimer;")(root,loader,switcher);
 return {root,requests,opened,notified,exits,switcher};
}
{
 const f=fixture();f.root.claimCommunityTimer();f.root.claimCommunityTimer();
 assert.equal(f.requests.length,1);f.requests[0].ok({app,slot:1});
 assert.deepEqual(f.opened,[app]);assert.deepEqual(f.root.touchPlugins,[app]);
 f.root.claimCommunityTimer();f.requests[1].ok({app,slot:2});
 assert.deepEqual(f.notified,[2]);assert.equal(f.opened.length,1);assert.equal(f.exits.length,0);
}
{
 const f=fixture();f.root.standbyBlack=true;f.root.claimCommunityTimer();assert.equal(f.requests.length,0);
 f.root.standbyBlack=false;f.switcher.opened=true;f.root.claimCommunityTimer();assert.equal(f.requests.length,0);
 f.switcher.opened=false;f.root.claimCommunityTimer();f.requests[0].fail();f.root.claimCommunityTimer();assert.equal(f.requests.length,2);
}
console.log("Community timer native claim, existing app dispatch and guards: OK");
