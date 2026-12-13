const test=require("node:test"),assert=require("node:assert/strict");
const fs=require("node:fs"),vm=require("node:vm"),path=require("node:path");
const source=fs.readFileSync(path.join(__dirname,"plugin-apps.js"),"utf8");
const start=source.indexOf("  const packagedCatalogIcons=new Set([");
const stop=source.indexOf("  function renderCatalog(entries,installed){",start);
if(start<0||stop<0)throw Error("Unable to locate catalog artwork renderer");
const code=source.slice(start,stop);
function render(app,installed=[]){
 const catalogInstalled=installed;
 const element=(tag,text,cls)=>({
  tag,textContent:text||"",className:cls||"",children:[],handlers:{},
  addEventListener(event,fn){this.handlers[event]=fn;},
  append(child){this.children.push(child);}
 });
 const run=vm.runInNewContext(code+"; catalogArtwork;",{catalogInstalled,element});
 const card=run(app);
 return {card,img:card.children.find(v=>v.tag==="img")};
}
test("installed card and catalog card use identical package cover",()=>{
 const installed={id:"community.mupi-wasserschlacht",name:"MuPi Water Battle",cover:"cover.jpg"};
 const listed={id:installed.id,name:installed.name,icon:"examples/mupi-wasserschlacht/cover.jpg"};
 const a=render(installed,[installed]),b=render(listed,[installed]);
 assert.equal(a.img.src,"/api/plugin-apps/assets/community.mupi-wasserschlacht/cover.jpg");
 assert.equal(b.img.src,a.img.src);
});
test("uninstalled card chooses vetted official manifest cover before bundled thumbnail",()=>{
 const listed={id:"community.mupi-wasserschlacht",name:"MuPi Water Battle",icon:"examples/mupi-wasserschlacht/cover.jpg"};
 const {img}=render(listed,[]);
 assert.equal(img.src,"https://raw.githubusercontent.com/splitti/MuPiBox-NG-Plugins/main/examples/mupi-wasserschlacht/cover.jpg");
 img.handlers.error();
 assert.equal(img.src,"/admin/icons/community-apps/community.mupi-wasserschlacht.webp");
});
test("malicious icon/cover never creates arbitrary external image request",()=>{
 const app={id:"community.mupi-wasserschlacht",name:"Bad",icon:"https://attack.invalid/a.jpg",cover:"../secret.jpg"};
 const {img}=render(app,[app]);
 assert.equal(img.src,"/admin/icons/community-apps/community.mupi-wasserschlacht.webp");
});
