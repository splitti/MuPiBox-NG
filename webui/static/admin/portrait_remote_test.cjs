const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const source=fs.readFileSync(require('node:path').join(__dirname,'admin.js'),'utf8');
const snippet=source.slice(source.indexOf('function remoteNativeTouchPoint('),source.indexOf('function remoteDisplayPoint('));
const point=vm.runInNewContext(snippet+'; remoteNativeTouchPoint');
test('remote touch maps upright preview corners to the unrotated plane',()=>{
 for(const [rotation,expected] of [[0,[0,0,799,479]],[90,[799,0,0,479]],
  [180,[799,479,0,0]],[270,[0,479,799,0]]]){
  const a=point(0,0,rotation),b=point(1,1,rotation);
  assert.deepEqual([a.x,a.y,b.x,b.y],expected);
 }
 assert.equal(point(-2,3,0).x,0);
 assert.equal(point(-2,3,0).y,479);
});
test('preview derives aspect ratio from actual JPEG geometry',()=>{
 const fit=source.slice(source.indexOf('function fitRemoteDisplayFrame('),source.indexOf('function updateRemoteDisplayClock('));
 const styles={};
 const shell={clientWidth:480,clientHeight:800,style:{setProperty(k,v){styles[k]=v}}};
 const img={naturalWidth:800,naturalHeight:480,style:{}};
 const ctx={remoteDisplayStatus:{rotation:90},$:id=>id==='remote-display-shell'?shell:img};
 vm.runInNewContext(fit+'; fitRemoteDisplayFrame()',ctx);
 assert.equal(styles['--remote-view-ratio'],'0.6');
 assert.equal(img.style.width,'800px');assert.equal(img.style.height,'480px');
 ctx.remoteDisplayStatus.rotation=0;img.naturalWidth=480;img.naturalHeight=800;
 vm.runInNewContext(fit+'; fitRemoteDisplayFrame()',ctx);
 assert.equal(img.style.width,'480px');assert.equal(img.style.height,'800px');
});
