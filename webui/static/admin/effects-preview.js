'use strict';
(function(){
 // Calendar parity with ui/qtquick/EffectCalendar.js (covered by a regression test).
 function easter(year){
  const a=year%19,b=Math.floor(year/100),c=year%100,d=Math.floor(b/4),e=b%4;
  const f=Math.floor((b+8)/25),g=Math.floor((b-f+1)/3),h=(19*a+b-d-g+15)%30;
  const i=Math.floor(c/4),k=c%4,l=(32+2*e+2*i-h-k)%7,m=Math.floor((a+11*h+22*l)/451),n=h+l-7*m+114;
  return Date.UTC(year,Math.floor(n/31)-1,n%31+1);
 }
 function resolve(mode, date, seasons, birthdays) {
    if (["snow","confetti","bubbles","leaves","fireflies","fireworks","halloween","ghosts","birthday"].indexOf(mode)>=0) return mode
    if (!date || isNaN(date.getTime())) return "off"
    if (mode==="snow-december") return date.getMonth()===11 ? "snow" : "off"
    if (mode!=="auto") return "off"
    if (!Array.isArray(seasons)) seasons=["christmas","newyear","carnival","summer","autumn"]
    function enabled(key) { return seasons.indexOf(key)>=0 }
    var month=date.getMonth(),day=date.getDate()
    var key=("0"+(month+1)).slice(-2)+"-"+("0"+day).slice(-2)
    if (enabled("birthday") && Array.isArray(birthdays) && birthdays.indexOf(key)>=0) return "birthday"
    if (enabled("newyear") && ((month===11 && day===31)||(month===0 && day===1))) return "fireworks"
    if (month===9 && day>=24) {
        if (enabled("ghosts")) return "ghosts"
        if (enabled("halloween")) return "halloween"
    }
    var today=Date.UTC(date.getFullYear(),month,day)
    var toEaster=(easter(date.getFullYear())-today)/86400000
    if (enabled("carnival") && toEaster>=46 && toEaster<=52) return "confetti"
    if (enabled("christmas") && month===11) return "snow"
    if (enabled("summer") && month>=5 && month<=7) return date.getHours()>=19 || date.getHours()<6 ? "fireflies" : "bubbles"
    if (enabled("autumn") && month>=8 && month<=10) return "leaves"
    return "off"
}
 function boxDate(now,zone){
  if(!zone)return now;
  try{
   const parts=Object.fromEntries(new Intl.DateTimeFormat('en-GB',{timeZone:zone,year:'numeric',month:'numeric',day:'numeric',hour:'numeric',hourCycle:'h23'}).formatToParts(now).map(p=>[p.type,p.value]));
   return new Date(+parts.year,+parts.month-1,+parts.day,+parts.hour);
  }catch{return now}
 }
 const artwork={};
 if(typeof Image!=='undefined')for(const shape of ['ghost','bat','pumpkin','gift']){const img=new Image();img.src='/admin/effect-art/'+shape+'.svg';artwork[shape]=img}
 const colors=['#e8a94b','#d96991','#67c8d4','#a4d36a','#c6a4ef','#fff1a1'];
 const leaves=['#d89532','#bc5c35','#d1ae45','#a8452e'];
 const lights=['#ffdf76','#f5f7ad','#e5ff9b'];
 const W=800,H=480,rand=(a,b)=>a+Math.random()*(b-a),pick=a=>a[Math.floor(Math.random()*a.length)];
 function simulation(){
  let kind='off',intensity='low',particles=[],sinceBurst=0;
  const isBurst=()=>kind==='confetti'||kind==='fireworks';
  const cap=()=>intensity==='high'?40:intensity==='normal'?32:24;
  const figure=()=>['halloween','ghosts','birthday'].includes(kind);
  const count=()=>figure()?(intensity==='high'?9:intensity==='normal'?6:3):kind==='snow'?cap():intensity==='high'?24:intensity==='normal'?18:12;
  function drift(progress=0){
   return {progress,seed:Math.random(),phase:rand(0,Math.PI*2),sway:rand(4,18),reverse:Math.random()<.5,shape:kind==="ghosts"?"ghost":kind==="birthday"?"gift":Math.random()<.5?"bat":"pumpkin",
    size:figure()?rand(36,56):kind==='snow'?rand(2,7):kind==='bubbles'?rand(14,38):kind==='fireflies'?rand(3,8):rand(8,21),
    duration:figure()?rand(8,20):kind==='snow'?rand(15,30):rand(16,32),alpha:rand(.32,.75),tint:pick(kind==='fireflies'?lights:leaves),pop:0};
  }
  function position(p){
   const q=p.progress,s=p.size;
   if(figure())return {x:(p.reverse?1-q:q)*(W+2*s)-s/2,y:p.seed*(H-s)+s/2+Math.sin(q*8+p.phase)*18};
   const sway=kind==='snow'?p.sway:kind==='bubbles'?15:kind==='fireflies'?28:35;
   const x=p.seed*(W-s)+Math.sin(q*(kind==='snow'?7:8)+p.phase)*sway;
   const y=kind==='fireflies'?(0.15+0.7*q)*H+Math.cos(q*8+p.phase)*18:kind==='bubbles'?H-(H+s)*q:-s+(H+2*s)*q;
   return {x:x+s/2,y:y+s/2};
  }
  function reset(next,level){
   kind=next;intensity=level;particles=[];sinceBurst=0;
   if(kind!=='off'&&!isBurst())particles=Array.from({length:count()},(_,i)=>drift((i+Math.random())/count()));
  }
  function interact(x,y){
   if(isBurst()){
    const n=Math.min(cap()-particles.length,intensity==='high'?18:intensity==='normal'?14:10);
    for(let i=0;i<n;i++){
     const angle=rand(0,Math.PI*2),speed=kind==='fireworks'?rand(35,90):rand(20,85);
     particles.push({x,y,vx:Math.cos(angle)*speed,vy:Math.sin(angle)*speed-(kind==='confetti'?45:0),size:kind==='fireworks'?rand(3,6):rand(4,9),tint:pick(colors),age:0,lifetime:kind==='fireworks'?rand(.8,1.5):rand(1.6,2.7),rotation:rand(0,Math.PI*2),spin:rand(.7,3.3)});
    }
    sinceBurst=0;
   }else if(kind==='bubbles'){
    const p=particles.find(p=>{const pos=position(p);return !p.pop&&Math.hypot(pos.x-x,pos.y-y)<p.size/2+12});
    if(p)p.pop=.001;
   }
  }
  function demo(){
   if(isBurst())interact(rand(W*.2,W*.8),rand(H*.2,H*.7));
   else if(kind==='bubbles'){const p=particles.find(p=>!p.pop);if(p){const pos=position(p);interact(pos.x,pos.y)}}
  }
  function step(dt,automatic=true){
   if(isBurst()){
    sinceBurst+=dt;
    if(automatic&&sinceBurst>2.8)demo();
    for(const p of particles){p.age+=dt;p.x+=p.vx*dt;p.y+=p.vy*dt;p.vy+=(kind==='confetti'?55:18)*dt;p.rotation+=p.spin*dt}
    particles=particles.filter(p=>p.age<p.lifetime&&p.y<H+15);
   }else for(let i=0;i<particles.length;i++){
    const p=particles[i];
    if(p.pop){p.pop+=dt;if(p.pop>=.18)particles[i]=drift()}
    else {p.progress+=dt/p.duration;if(p.progress>=1)particles[i]=drift()}
   }
  }
  function draw(ctx){
   ctx.clearRect(0,0,W,H);
   for(const p of particles){
    ctx.save();
    const pos=isBurst()?p:position(p);
    ctx.translate(pos.x,pos.y);
    const r=p.size/2;
    if(isBurst()){
     ctx.globalAlpha=Math.max(0,.8*(1-p.age/p.lifetime));ctx.fillStyle=p.tint;
     if(kind==='confetti'){ctx.rotate(p.rotation);ctx.fillRect(-r,-r*.55,p.size,p.size*.55)}
     else{ctx.beginPath();ctx.arc(0,0,r,0,Math.PI*2);ctx.fill()}
    }else if(figure()){
     ctx.globalAlpha=(p.shape==='ghost'?.35:.72)*Math.min(1,p.progress*8,(1-p.progress)*8);
     ctx.rotate(Math.sin(p.progress*10+p.phase)*.21);
     const img=artwork[p.shape];if(img?.complete&&img.naturalWidth)ctx.drawImage(img,-r,-r,p.size,p.size);
    }else if(kind==='snow'){
     ctx.globalAlpha=p.alpha;ctx.fillStyle='#fff';ctx.beginPath();ctx.arc(0,0,r,0,Math.PI*2);ctx.fill();
     if(p.size>4){ctx.strokeStyle='#7b8da3';ctx.lineWidth=.6;ctx.stroke()}
    }else if(kind==='bubbles'){
     const scale=1+p.pop/.18*.65;ctx.scale(scale,scale);ctx.globalAlpha=.65*(1-p.pop/.18);
     ctx.fillStyle='#6ed9ff16';ctx.strokeStyle='#b9e8f7';ctx.lineWidth=1;ctx.beginPath();ctx.arc(0,0,r,0,Math.PI*2);ctx.fill();ctx.stroke();
     ctx.fillStyle='#ffffffd9';ctx.beginPath();ctx.ellipse(-r*.36,-r*.45,r*.23,r*.11,-.55,0,Math.PI*2);ctx.fill();
    }else if(kind==='fireflies'){
     ctx.globalAlpha=(.25+.4*(1+Math.sin(p.progress*12+p.phase))/2)*Math.min(1,p.progress*8,(1-p.progress)*8);
     ctx.fillStyle=p.tint;ctx.beginPath();ctx.arc(0,0,r*2.2,0,Math.PI*2);ctx.globalAlpha*=.25;ctx.fill();ctx.globalAlpha*=4;ctx.beginPath();ctx.arc(0,0,r,0,Math.PI*2);ctx.fill();
    }else{
     ctx.rotate(p.progress*5.2+p.phase);ctx.globalAlpha=.65;ctx.fillStyle=p.tint;ctx.beginPath();ctx.ellipse(0,0,r,r*.62,0,0,Math.PI*2);ctx.fill();ctx.strokeStyle='#775c39';ctx.beginPath();ctx.moveTo(-r*.75,0);ctx.lineTo(r*.75,0);ctx.stroke();
    }
    ctx.restore();
   }
  }
  return {reset,interact,demo,step,draw,get kind(){return kind},get particles(){return particles},isBurst};
 }
 if(typeof module==='object'&&module.exports){module.exports={resolve,boxDate,simulation};return}
 const panel=document.getElementById('effects-preview'),canvas=document.getElementById('effects-preview-canvas');
 if(!panel||!canvas)return;
 const ctx=canvas.getContext('2d');if(!ctx)return;
 const mode=document.getElementById('effects-preview-mode'),level=document.querySelector('[name="effects_intensity"]');
 const status=document.getElementById('effects-preview-status'),help=document.getElementById('effects-preview-help'),demo=document.getElementById('effects-preview-demo'),pause=document.getElementById('effects-preview-pause');
 const sim=simulation(),motion=window.matchMedia('(prefers-reduced-motion: reduce)');
 let route=false,intersecting=false,paused=motion.matches,frame=0,last=0,zone='',offset=0,key='',clock=0,manualDemo=0;
 const tr=(k,f)=>typeof t==='function'?t(k,f):f;
 const visible=()=>route&&intersecting&&!document.hidden&&panel.getClientRects().length>0;
 function stop(){if(frame)cancelAnimationFrame(frame);frame=0;last=0;clearTimeout(clock);clock=0;manualDemo=0}
 function configured(){const d=readEffects();return resolve(d.effects_mode,boxDate(new Date(Date.now()+offset),zone),d.effects_seasons,d.effects_birthdays)}
 function current(){return mode.value==='configured'?configured():mode.value}
 function update(){
  const kind=current(),next=kind+'/'+level.value,changed=next!==key;
  if(changed){sim.reset(kind,level.value);key=next;last=0;manualDemo=0;if(sim.isBurst()&&!paused)sim.demo()}
  const option=Array.from(mode.options).find(o=>o.value===kind);
  const activeOption=Array.from(mode.options).find(o=>o.value===configured());
  status.textContent=tr('effects_preview_current','Currently active')+': '+(activeOption?.textContent||tr('effects_off','Off'))+(mode.value==='configured'?'':' · '+(option?.textContent||''));
  help.textContent=kind==='bubbles'?tr('effects_preview_bubbles','Tap a bubble to pop it.'):sim.isBurst()?tr('effects_preview_touch','Click or tap to trigger the effect.'):kind==='off'?tr('effects_preview_inactive','No effect active.'):tr('effects_preview_ambient','Continuous animation.');
  if(mode.value==='configured'&&!zone)help.textContent+=' '+tr('effects_preview_browser_time','Using browser time until box time is available.');
  canvas.dataset.interactive=String(sim.isBurst()||kind==='bubbles');demo.hidden=!(sim.isBurst()||kind==='bubbles');
  pause.disabled=kind==='off';pause.setAttribute('aria-pressed',String(paused));pause.textContent=paused?tr('effects_preview_resume','Resume preview'):tr('effects_preview_pause','Pause preview');
  if(!visible()){stop();return}
  if(changed||!frame)sim.draw(ctx);
  if(!clock)clock=setTimeout(()=>{clock=0;update()},30000);
  if(kind!=='off'&&(!paused||manualDemo>0)&&!frame)frame=requestAnimationFrame(tick);
  if((kind==='off'||paused&&!manualDemo)&&frame){cancelAnimationFrame(frame);frame=0;last=0}
 }
 function tick(now){
  frame=0;if(!visible()||sim.kind==='off'||paused&&!manualDemo){last=0;return}
  const dt=last?Math.min(.08,(now-last)/1000):0;last=now;
  sim.step(dt,!paused);sim.draw(ctx);
  if(paused){manualDemo=Math.max(0,manualDemo-dt);if(!manualDemo){last=0;return}}
  frame=requestAnimationFrame(tick);
 }
 function trigger(x,y){
  if(!visible()||demo.hidden)return;
  if(x===undefined)sim.demo();else sim.interact(x,y);
  if(paused)manualDemo=3;
  update();
 }
 canvas.addEventListener('pointerdown',e=>{const rect=canvas.getBoundingClientRect();trigger((e.clientX-rect.left)*W/rect.width,(e.clientY-rect.top)*H/rect.height)});
 demo.addEventListener('click',()=>trigger());
 pause.addEventListener('click',()=>{paused=!paused;manualDemo=0;last=0;update()});
 motion.addEventListener('change',()=>{paused=motion.matches;manualDemo=0;update()});
 for(const input of [mode,level])input.addEventListener('change',update);
 document.addEventListener('mupibox-effects-settings',update);
 document.addEventListener('mupibox-admin-locale',update);
 document.addEventListener('mupibox-box-time',e=>{zone=e.detail.timezone||'';const parsed=Date.parse(e.detail.localTime);offset=Number.isFinite(parsed)?parsed-Date.now():0;update()});
 document.addEventListener('mupibox-admin-route',e=>{route=e.detail.view==='box'&&e.detail.subview==='effects';update()});
 document.addEventListener('visibilitychange',update);
 window.addEventListener('pagehide',stop);
 window.addEventListener('pageshow',update);
 const observer=new IntersectionObserver(entries=>{intersecting=entries[0].isIntersecting;update()});observer.observe(canvas);
 const section=panel.closest('[data-admin-view]');route=!!section&&!section.hidden&&section.dataset.activeSubview==='effects';
 update();
})();
