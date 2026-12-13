// MuPiHAT battery-history visualisation, no third-party chart library.
let batteryHistoryData=null;
let batteryHistoryTimezone='';
const batteryHistoryNS='http://www.w3.org/2000/svg';

function batteryHistoryT(key,de,en){
 return t(key,locale==='de'?de:en)
}
function batteryHistoryDate(value,full=false){
 try{
  return new Intl.DateTimeFormat(locale||'de',{timeZone:batteryHistoryTimezone||undefined,
   month:full?'2-digit':undefined,day:full?'2-digit':undefined,
   hour:'2-digit',minute:'2-digit'}).format(new Date(value))
 }catch(_){return new Date(value).toLocaleString()}
}
function batteryHistorySVG(tag,attrs={},text=''){
 const element=document.createElementNS(batteryHistoryNS,tag);
 for(const [key,value] of Object.entries(attrs))element.setAttribute(key,String(value));
 if(text)element.textContent=text;
 return element
}
// Operating states (Phase 45b), colours from the colour-blind-safe Okabe-Ito
// palette; the metric curve keeps the accent colour on top of the bands.
const batteryPowerStates=[
 {id:'playing',color:'#E69F00',key:'power_state_playing',de:'Wiedergabe',en:'Playing'},
 {id:'in_use',color:'#009E73',key:'power_state_in_use',de:'In Benutzung',en:'In use'},
 {id:'idle',color:'#F0E442',key:'power_state_idle',de:'Idle (gedimmt, Bildschirmschoner)',en:'Idle (dimmed, screensaver)'},
 {id:'display_off',color:'#CC79A7',key:'power_state_display_off',de:'Display aus',en:'Display off'},
 {id:'standby',color:'#999999',key:'power_state_standby',de:'Standby',en:'Standby'},
];
function batteryPowerState(id){return batteryPowerStates.find(state=>state.id===id)}
function batteryPowerStateLabel(id){
 const state=batteryPowerState(id);
 return state?batteryHistoryT(state.key,state.de,state.en):batteryHistoryT('power_state_unknown','Unbekannt','Unknown')
}
function batteryHistoryMetric(){
 return document.getElementById('battery-history-metric')?.value||'percent'
}
function renderBatteryChart(samples,hours){
 const svg=document.getElementById('battery-history-chart');
 svg.replaceChildren();svg.setAttribute('viewBox','0 0 860 264');
 const metric=batteryHistoryMetric(), valid=[];
 const scale=metric==='voltage_mv'?0.001:1;
 const unit=metric==='percent'||metric==='cpu_percent'?'%':metric==='voltage_mv'?'V':metric==='current_ma'?'mA':'°C';
 const now=Date.now(),start=now-hours*3600000;
 for(const s of samples){
  if(s[metric]!==null&&s[metric]!==undefined && Number.isFinite(s[metric]))valid.push({x:new Date(s.timestamp).getTime(),y:Number(s[metric])*scale,s});
 }
 if(!valid.length){
  svg.append(batteryHistorySVG('text',{x:430,y:132,'text-anchor':'middle',fill:'var(--muted)'},batteryHistoryT('battery_history_no_metric','Für diesen Messwert liegen noch keine Daten vor.','No data for this metric yet.')));
  return
 }
 const low=Math.min(...valid.map(v=>v.y)),high=Math.max(...valid.map(v=>v.y));
 const pad=Math.max((high-low)*.12,metric==='percent'||metric==='cpu_percent'?3:metric==='voltage_mv'?0.06:metric==='temperature_c'?1:10);
 const fixedPercent=metric==='percent'||metric==='cpu_percent';
 let yMin=fixedPercent?0:low-pad;
 let yMax=fixedPercent?100:high+pad;
 if(yMin===yMax){yMin-=1;yMax+=1}
 const X=x=>50+(x-start)/(now-start)*784;
 const Y=y=>226-(y-yMin)/(yMax-yMin)*185;
 renderBatteryStateBands(svg,samples,X,hours);
 for(let i=0;i<=4;i++){
  const y=226-185*i/4,mark=yMin+(yMax-yMin)*i/4;
  svg.append(batteryHistorySVG('line',{x1:50,y1:y,x2:834,y2:y,stroke:'var(--line)','stroke-width':1}));
  svg.append(batteryHistorySVG('text',{x:44,y:y+4,'text-anchor':'end',fill:'var(--muted)','font-size':12},(fixedPercent||metric==='current_ma'?mark.toFixed(0):mark.toFixed(1))+unit))
 }
 for(let i=0;i<=4;i++){
  const time=start+(now-start)*i/4;
  svg.append(batteryHistorySVG('text',{x:X(time),y:253,'text-anchor':i===0?'start':i===4?'end':'middle',fill:'var(--muted)','font-size':12},batteryHistoryDate(time,hours===168)))
 }
 // Do not join invalid values, absent battery or telemetry gaps across restarts.
 const gap=hours===24?3.5*60000:12*60000;
 let points=[],previous=null;
 function flush(){
  if(points.length>1)svg.append(batteryHistorySVG('polyline',{points:points.join(' '),stroke:'var(--accent)',fill:'none','stroke-width':2.8,'stroke-linecap':'round','stroke-linejoin':'round'}));
  else if(points.length===1){const [x,y]=points[0].split(',');svg.append(batteryHistorySVG('circle',{cx:x,cy:y,r:3,fill:'var(--accent)'}))}
  points=[]
 }
 for(const s of samples){
  const ms=new Date(s.timestamp).getTime();
  const value=s[metric];
  if(value===null||value===undefined||!Number.isFinite(value)||(metric!=='cpu_percent'&&!s.battery_present)){
   flush();previous=null;continue
  }
  if(previous && ms-previous>gap)flush();
  points.push(X(ms).toFixed(1)+','+Y(Number(value)*scale).toFixed(1));
  previous=ms
 }
 flush();
 batteryHistoryHover(svg,samples,X,Y,metric,scale,start,now,hours)
}
// Hover/touch tooltip with every value of the nearest sample.
function batteryHistoryHover(svg,samples,X,Y,metric,scale,start,now,hours){
 const wrap=svg.parentElement;
 let tip=wrap.querySelector('.battery-history-tooltip');
 if(!tip){tip=document.createElement('div');tip.className='battery-history-tooltip';tip.hidden=true;wrap.append(tip)}
 tip.hidden=true;
 const points=samples.map(s=>({ms:new Date(s.timestamp).getTime(),s})).filter(p=>p.ms>=start-60000);
 if(!points.length)return;
 const cursor=batteryHistorySVG('line',{y1:41,y2:226,stroke:'var(--muted)','stroke-width':1,'stroke-dasharray':'3 3',visibility:'hidden','pointer-events':'none'});
 const dot=batteryHistorySVG('circle',{r:4.5,fill:'var(--accent)',stroke:'var(--panel2)','stroke-width':2,visibility:'hidden','pointer-events':'none'});
 const area=batteryHistorySVG('rect',{x:50,y:41,width:784,height:185,fill:'transparent',style:'cursor:crosshair;touch-action:pan-y'});
 svg.append(cursor,dot,area);
 const fmt=(v,unit,digits=0)=>v==null||!Number.isFinite(v)?'—':Number(v).toFixed(digits)+' '+unit;
 const maxGap=hours===24?3.5*60000:12*60000;
 const hide=()=>{tip.hidden=true;cursor.setAttribute('visibility','hidden');dot.setAttribute('visibility','hidden')};
 const show=event=>{
  const ctm=svg.getScreenCTM();if(!ctm)return;
  const pt=svg.createSVGPoint();pt.x=event.clientX;pt.y=event.clientY;
  const x=pt.matrixTransform(ctm.inverse()).x;
  const ms=start+(x-50)/784*(now-start);
  let best=points[0];
  for(const p of points)if(Math.abs(p.ms-ms)<Math.abs(best.ms-ms))best=p;
  if(Math.abs(best.ms-ms)>maxGap){hide();return}
  const s=best.s,cx=X(best.ms);
  cursor.setAttribute('x1',cx);cursor.setAttribute('x2',cx);cursor.setAttribute('visibility','visible');
  const value=s[metric];
  if(value!=null&&Number.isFinite(value)){dot.setAttribute('cx',cx);dot.setAttribute('cy',Y(Number(value)*scale));dot.setAttribute('visibility','visible')}else dot.setAttribute('visibility','hidden');
  const rows=[
   [batteryHistoryT('battery_percent','Akkustand','Battery level'),fmt(s.percent,'%')],
   [batteryHistoryT('mupihat_battery_voltage','Akkuspannung','Battery voltage'),fmt(s.voltage_mv==null?null:s.voltage_mv/1000,'V',2)],
   [batteryHistoryT('mupihat_battery_current','Lade-/Entladestrom','Charge/discharge current'),fmt(s.current_ma,'mA')],
   [batteryHistoryT('mupihat_temperature','Temperatur','Temperature'),fmt(s.temperature_c,'°C',1)],
   [batteryHistoryT('battery_history_cpu','CPU-Auslastung','CPU load'),fmt(s.cpu_percent,'%',1)]];
  tip.replaceChildren();
  const head=document.createElement('strong');head.textContent=batteryHistoryDate(best.ms,true);tip.append(head);
  const state=document.createElement('div');state.className='battery-history-tooltip-state';
  const meta=batteryPowerState(s.power_state);
  if(meta){const sw=document.createElement('i');sw.className='battery-state-swatch';sw.style.background=meta.color;state.append(sw)}
  state.append(document.createTextNode(batteryPowerStateLabel(s.power_state)+(s.charging?' · '+batteryHistoryT('battery_history_charge','Laden','Charging'):'')));tip.append(state);
  const dl=document.createElement('dl');
  for(const [k,v] of rows){const dt=document.createElement('dt');dt.textContent=k;const dd=document.createElement('dd');dd.textContent=v;dl.append(dt,dd)}
  tip.append(dl);tip.hidden=false;
  const box=wrap.getBoundingClientRect(),px=(cx/860)*box.width;
  const w=tip.offsetWidth||200;
  tip.style.left=Math.max(4,Math.min(box.width-w-4,px+12>box.width-w-4?px-w-12:px+12))+'px';
  tip.style.top='8px'
 };
 area.addEventListener('pointermove',show);
 area.addEventListener('pointerdown',show);
 area.addEventListener('pointerleave',hide)
}
// Background bands: one rectangle per run of the same operating state. A
// telemetry gap ends a run, so missing data is never painted as a state.
function renderBatteryStateBands(svg,samples,X,hours){
 const gap=hours===24?3.5*60000:12*60000, step=hours===24?60000:5*60000;
 const group=batteryHistorySVG('g',{'aria-hidden':'true'});
 let runStart=null,runState='',last=null,title=null;
 const close=end=>{
  const state=batteryPowerState(runState);
  if(state&&runStart!==null){
   const x1=Math.max(50,X(runStart)),x2=Math.min(834,Math.max(X(end),x1+1));
   if(x2<=x1)return;
   const rect=batteryHistorySVG('rect',{x:x1.toFixed(1),y:41,width:(x2-x1).toFixed(1),height:185,fill:state.color,'fill-opacity':.22});
   title=batteryHistorySVG('title',{},batteryPowerStateLabel(runState));rect.append(title);group.append(rect)
  }
 };
 for(const s of samples){
  const ms=new Date(s.timestamp).getTime(), state=s.power_state||'';
  if(last!==null&&(ms-last>gap||state!==runState)){close(ms-last>gap?last+step:ms);runStart=null}
  if(runStart===null){runStart=ms;runState=state}
  last=ms
 }
 if(last!==null)close(last+step);
 svg.append(group)
}
function batteryDuration(minutes){
 const h=Math.floor(minutes/60),m=minutes%60;
 return h?h+' h '+String(m).padStart(2,'0')+' min':m+' min'
}
function renderBatteryStates(data){
 const legend=document.getElementById('battery-history-legend');
 const table=document.getElementById('battery-history-states');
 if(!legend||!table)return;
 legend.replaceChildren();table.replaceChildren();
 const states=(data.states||[]).filter(s=>s.state!=='unknown');
 for(const state of batteryPowerStates){
  if(!states.some(s=>s.state===state.id))continue;
  const item=document.createElement('span');item.className='battery-state-legend-item';
  const swatch=document.createElement('i');swatch.style.background=state.color;
  item.append(swatch,document.createTextNode(batteryPowerStateLabel(state.id)));legend.append(item)
 }
 if(!states.length){
  const empty=document.createElement('p');empty.className='hint';
  empty.textContent=batteryHistoryT('battery_state_no_data','Noch keine Betriebszustände erfasst. Sie werden ab dieser Version minütlich aufgezeichnet.','No operating states recorded yet. They are recorded every minute from this version on.');
  table.append(empty);return
 }
 const head=['battery_state_col_state:Zustand:State','battery_state_col_time:Zeit:Time','battery_state_col_current:Ø Entladestrom:Avg. discharge','battery_state_col_rate:Verbrauch:Drain','battery_state_col_runtime:Laufzeit bei vollem Akku:Runtime on full battery','battery_state_col_cpu:Ø CPU:Avg. CPU'];
 const tbl=document.createElement('table');tbl.className='battery-state-table';
 const tr=document.createElement('tr');
 for(const h of head){const [k,de,en]=h.split(':');const th=document.createElement('th');th.scope='col';th.textContent=batteryHistoryT(k,de,en);tr.append(th)}
 const thead=document.createElement('thead');thead.append(tr);tbl.append(thead);
 const body=document.createElement('tbody');
 for(const s of data.states||[]){
  const row=document.createElement('tr');
  const name=document.createElement('th');name.scope='row';
  const meta=batteryPowerState(s.state);
  if(meta){const swatch=document.createElement('i');swatch.className='battery-state-swatch';swatch.style.background=meta.color;name.append(swatch)}
  name.append(document.createTextNode(batteryPowerStateLabel(s.state)));row.append(name);
  const cells=[
   batteryDuration(s.minutes)+' · '+Math.round((s.share||0)*100)+' %',
   s.avg_discharge_ma==null?'—':s.avg_discharge_ma+' mA',
   s.drop_per_hour==null?'—':s.drop_per_hour.toFixed(1)+' %/h',
   s.full_runtime_hours==null?'—':'≈ '+s.full_runtime_hours.toFixed(1)+' h',
   s.avg_cpu_percent==null?'—':s.avg_cpu_percent.toFixed(1)+' %'];
  for(const c of cells){const td=document.createElement('td');td.textContent=c;row.append(td)}
  body.append(row)
 }
 tbl.append(body);table.append(tbl);
 const note=document.createElement('p');note.className='hint';
 note.textContent=batteryHistoryT('battery_state_note','Verbrauch und Laufzeit erscheinen erst nach mindestens 30 Minuten Akkubetrieb im jeweiligen Zustand.','Drain and runtime appear after at least 30 minutes on battery in a state.');
 table.append(note)
}
function renderBatteryHistory(data){
 batteryHistoryData=data;
 const samples=data.samples||[];
 const summary=document.getElementById('battery-history-summary');
 const sessions=document.getElementById('battery-history-sessions');
 summary.replaceChildren();sessions.replaceChildren();
 summary.append(statusItem(batteryHistoryT('battery_history_samples','Messpunkte','Samples'),String(data.record_count??samples.length)));
 const last=samples[samples.length-1];
 summary.append(statusItem(batteryHistoryT('battery_history_last','Letzte Messung','Last sample'),last?batteryHistoryDate(last.timestamp,true):'—'));
 const runtime=data.estimate_minutes==null?'—':'≈ '+Math.floor(data.estimate_minutes/60)+' h '+(data.estimate_minutes%60)+' min';
 summary.append(statusItem(batteryHistoryT('battery_history_runtime','Restlaufzeit (Schätzung)','Estimated runtime'),runtime));
 renderBatteryChart(samples,data.hours);
 renderBatteryStates(data);
 if(!(data.sessions||[]).length){
  const empty=document.createElement('p');empty.className='hint';
  empty.textContent=batteryHistoryT('battery_history_no_sessions','Noch keine zusammenhängenden Lade-/Entladephasen erfasst.','No complete charge/discharge intervals recorded yet.');
  sessions.append(empty);return
 }
 for(const session of data.sessions){
  const card=document.createElement('div');card.className='battery-history-session';
  const title=document.createElement('strong');title.textContent=session.mode==='charging'?
   batteryHistoryT('battery_history_charge','Laden','Charging'):batteryHistoryT('battery_history_discharge','Entladen','Discharging');
  if(!session.complete)title.textContent+=' · '+(Date.now()-new Date(session.end).getTime()<=3*60000?batteryHistoryT('battery_history_ongoing','laufend','ongoing'):batteryHistoryT('battery_history_interrupted','unterbrochen','interrupted'));
  const time=document.createElement('small');
  time.textContent=batteryHistoryDate(session.start,true)+' – '+batteryHistoryDate(session.end,true);
  const formatChange=(v,unit)=>v==null?'—':(v>0?'+':'')+v+unit;
  const values=document.createElement('span');values.textContent=
   session.duration_minutes+' min · '+formatChange(session.percent_change,' %')+' · '+
   formatChange(session.voltage_change_mv,' mV')+
   (session.drop_per_hour!=null?' · '+session.drop_per_hour.toFixed(1)+' %/h':'');
  card.append(title,time,values);sessions.append(card)
 }
}
async function loadMuPiHATBatteryHistory(){
 const panel=document.getElementById('battery-history');
 if(!panel||panel.hidden)return;
 const state=document.getElementById('battery-history-state');
 const hours=Number(document.getElementById('battery-history-range').value)||24;
 state.textContent=batteryHistoryT('battery_history_loading','Lade Akku-Historie …','Loading battery history …');
 try{
  if(!batteryHistoryTimezone){
   try{const tz=await request('/api/admin/system/timezone');batteryHistoryTimezone=tz.timezone||''}catch(_){}
  }
  const data=await request('/api/mupihat/history?hours='+hours);
  // Guard against navigation/range changes during an in-flight request.
  if(Number(document.getElementById('battery-history-range').value)!==hours)return;
  renderBatteryHistory(data);
  state.textContent=batteryHistoryT('battery_history_retention','Ein Messwert pro Minute, bis zu 8 Tage gespeichert. Fehlende Messungen bleiben Lücken.','One sample per minute, up to 8 days retained. Missing observations stay as gaps.');
 }catch(err){state.textContent=batteryHistoryT('battery_history_error','Historie nicht verfügbar: ','History unavailable: ')+err.message}
}
document.getElementById('battery-history-range')?.addEventListener('change',loadMuPiHATBatteryHistory);
document.getElementById('battery-history-metric')?.addEventListener('change',()=>{if(batteryHistoryData)renderBatteryChart(batteryHistoryData.samples||[],batteryHistoryData.hours)});
document.getElementById('battery-history-refresh')?.addEventListener('click',loadMuPiHATBatteryHistory);
