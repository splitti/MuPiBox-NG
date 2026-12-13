'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const qml=fs.readFileSync(path.join(__dirname,'../App.qml'),'utf8');
const main=fs.readFileSync(path.join(__dirname,'../Main.qml'),'utf8');
const begin=qml.indexOf('    function resolveStartupApp()');
const end=qml.indexOf('    property int screenshotRequestedGeneration:',begin);
assert(begin>=0&&end>begin);
const app={id:'community.five-buttons',runtime:'web',category:'tools'};
function fixture(){
 const pages={web:{status:1,item:{loadedSuccessfully:false,loadError:''}},scene:{status:1,item:{sceneReady:false,sessionToken:'',errorMessage:''}},notes:{status:1,item:{receivedImage:false,failureCode:''}}};
 let requests=[],homeLoads=0,reveals=0,exits=0;
 const root={startupAutostartChecked:false,startupAutostartRequest:false,startupAutostartLoading:false,startupAutostartID:'',
 startupFallbackElapsed:true,homeReady:false,playerBootRestorePending:true,playerView:true,playerQueueViewOpen:true,touchPlugins:[],
 gamesView:false,gamesScreen:'menu',activeTouchPlugin:{},
 requestJson(method,url,payload,ok,fail){assert.equal(url,'/api/plugin-apps/touch/autostart');requests.push({ok,fail})},
 restorePlayerAfterUIRestart(){},refreshHome(){homeLoads++},cancelCoverLaunch(){},navPush(){},
 pluginActive(){return this.gamesView&&this.gamesScreen==='plugin'},
 exitTouchPlugin(){exits++;this.gamesView=false;this.gamesScreen='menu';this.activeTouchPlugin={}},
 showStartupUI(){if(this.startupAutostartChecked&&!this.startupAutostartLoading)reveals++}};
 Object.assign(root,new Function('root','Loader','communityWebLoader','communityQtSceneLoader','notesGuestLoader',
 qml.slice(begin,end)+'\nreturn {resolveStartupApp,completeStartupDecision,finishStartupApp,checkStartupRenderer};')(root,{Error:3},pages.web,pages.scene,pages.notes));
 return {root,pages,requests,counts:()=>({homeLoads,reveals,exits})};
}
{
 const f=fixture(),r=f.root;
 r.resolveStartupApp();r.resolveStartupApp();assert.equal(f.requests.length,1);
 f.requests[0].ok({app});assert.equal(r.pluginOrigin,'autostart');assert.equal(r.gamesView,true);assert.equal(r.playerView,false);
 assert.equal(r.playerBootRestorePending,false);assert.equal(f.counts().reveals,0);assert.equal(f.counts().homeLoads,0);
 r.checkStartupRenderer();assert.equal(f.counts().reveals,0);
 f.pages.web.item.loadedSuccessfully=true;r.checkStartupRenderer();assert.equal(f.counts().reveals,1);
 assert.equal(r.gamesView,true);assert.equal(f.counts().homeLoads,1);
 r.resolveStartupApp();assert.equal(f.requests.length,1);
}
{
 const f=fixture(),r=f.root;r.resolveStartupApp();f.requests[0].ok({app});
 f.pages.web.item.loadError='failed';r.checkStartupRenderer();
 assert.equal(f.counts().exits,1);assert.equal(f.counts().reveals,1);assert.equal(r.gamesView,false);
}
{
 const f=fixture(),r=f.root;r.resolveStartupApp();f.requests[0].ok({app:{...app,runtime:'qtquick-scene'}});
 f.pages.scene.item.sceneReady=true;r.checkStartupRenderer();assert.equal(f.counts().reveals,0);
 f.pages.scene.item.sessionToken='token';r.checkStartupRenderer();assert.equal(f.counts().reveals,1);
}
{
 const f=fixture(),r=f.root;r.resolveStartupApp();f.requests[0].ok({app:{...app,runtime:'qtquick'}});
 f.pages.notes.item.receivedImage=true;r.checkStartupRenderer();assert.equal(f.counts().reveals,1);
}
{
 const f=fixture(),r=f.root;r.resolveStartupApp();f.requests[0].ok({app});r.finishStartupApp(false);
 assert.equal(f.counts().exits,1);assert.equal(f.counts().reveals,1);
}
{
 const f=fixture(),r=f.root;r.resolveStartupApp();f.requests[0].fail(0);
 r.resolveStartupApp();assert.equal(f.requests.length,2);
 r.completeStartupDecision();f.requests[1].ok({app});
 assert.equal(r.gamesView,false);assert.equal(f.counts().reveals,1);
}
for(const data of [{app:null},{app:{id:'bad',runtime:'unsupported'}}]){
 const f=fixture();f.root.resolveStartupApp();f.requests[0].ok(data);assert.equal(f.counts().reveals,1);
}
assert.match(qml,/if \(startupUIShown \|\| !startupAutostartChecked \|\| startupAutostartLoading\) return/);
assert.match(qml,/if \(homeRequestRunning \|\| !startupAutostartChecked \|\| startupAutostartLoading\) return/);
assert.match(main,/appLoader\.item\.startupUIShown === true/);
console.log('Community app boot priority, fallback and renderer lifecycle: OK');
