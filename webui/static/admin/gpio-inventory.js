'use strict';
// Read-only GPIO inventory; never writes overlays or configures pins.
(()=>{
 const el=id=>document.getElementById(id);
 const translate=(key,fallback)=>typeof t==='function'?t(key,fallback):fallback;
 const section=el('gpio-inventory-section');
 if(!section)return;
 const body=el('gpio-pin-table-body');
 const notice=el('gpio-inventory-warning');
 const note=el('gpio-inventory-note');
 const refresh=el('gpio-inventory-refresh');
 const make=(tag,value,cls)=>{
  const node=document.createElement(tag);
  node.textContent=String(value);
  if(cls)node.className=cls;
  return node;
 };
 let busy=false;
 async function load(){
  if(busy||!section.open)return;
  busy=true;refresh.disabled=true;
  try{
   const result=await fetch('/api/admin/gpio/inventory',{credentials:'same-origin',cache:'no-store'});
   if(!result.ok)throw new Error('HTTP '+result.status);
   const data=await result.json();
   const rows=[];
   for(const pin of data.pins||[]){
    const tr=document.createElement('tr');
    const state=pin.status==='conflict'?translate('gpio_conflict','Konflikt'):
       pin.status==='used'?translate('gpio_used','Belegt'):translate('gpio_free','Frei');
    tr.append(make('td','GPIO'+pin.bcm),make('td',pin.physical),
      make('td',state,'gpio-'+pin.status),
      make('td',(pin.assignments||[]).map(x=>x.owner).join(' · ')||'—'));
    rows.push(tr);
   }
   body.replaceChildren(...rows);
   const conflicts=data.conflicts||[];
   notice.hidden=!conflicts.length;
   notice.textContent=conflicts.length?
       translate('gpio_conflict_hint','Mögliche Mehrfachbelegung auf BCM-Pins: ')+conflicts.join(', '):'';
   note.textContent=(data.spi_enabled?
       translate('gpio_spi_enabled','SPI ist in config.txt aktiviert. '):
       translate('gpio_spi_disabled','SPI ist in config.txt nicht aktiviert. '))+
       translate('gpio_note','Die Anzeige berücksichtigt bekannte Einstellungen und Boot-Overlays, nicht die tatsächliche externe Verkabelung.');
  }catch(error){
   notice.hidden=false;
   notice.textContent=translate('gpio_load_error','GPIO-Belegung konnte nicht geladen werden: ')+error.message;
  }finally{busy=false;refresh.disabled=false}
 }
 section.addEventListener('toggle',()=>{if(section.open)void load()});
 refresh.addEventListener('click',()=>void load());
})();
