const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');

function harness({promptText='ZURÜCKSETZEN',confirm=true,requestFails=false,profiles=[]}={}) {
  class Element {
    constructor(id=''){this.id=id;this.children=[];this.value='';this.textContent='';this.disabled=false;this.dataset={};this.listeners={};}
    addEventListener(name,listener){this.listeners[name]=listener;}
    replaceChildren(...children){this.children=[...children];}
    appendChild(child){this.children.push(child);}
    append(...children){this.children.push(...children);}
    get selectedOptions(){return this.children.filter(child=>child.value===this.value);}
    click(){return this.listeners.click?.();}
  }
  const ids=['listening-history-maintenance','listening-history-item','listening-history-status',
    'listening-history-reload','listening-history-reset-item','listening-history-reset-all',
    'listening-history-count','listening-history-filter','listening-history-profile'];
  const elements=Object.fromEntries(ids.map(id=>[id,new Element(id)]));
  const callbacks={};
  const requests=[];
  let history=[
    {provider:'spotify',context_id:'spotify:album:one',title:'Benjamin',tracks:42,completed:16,total_known:true},
    {provider:'local',context_id:'folder-two',title:'Bibi',tracks:3,completed:3},
  ];
  const request=async(url,opt={})=>{
    requests.push({url,body:opt.body?JSON.parse(opt.body):null});
    if(requestFails && url.endsWith('/reset'))throw Error('server rejected reset');
    // The history is per profile; '' is the box-wide mode.
    if(url.startsWith('/api/admin/listening-history?profile='))return {contexts:history,profiles,profile:new URL(url,'http://box').searchParams.get('profile')};
    if(url==='/api/admin/listening-history/reset'){
      if(opt.body===undefined)throw Error('missing POST');
      const input=JSON.parse(opt.body);
      assert.equal(input.confirm,'RESET_LISTENING_HISTORY');
      assert.equal(input.profile,elements['listening-history-profile'].value);
      if(input.scope==='all')history=[];
      else history=history.filter(x=>!(x.provider===input.provider&&x.context_id===input.context_id));
      return {reset:true,tracks_removed:4};
    }
    throw Error('unexpected API call '+url);
  };
  const document={
    getElementById:id=>elements[id],
    addEventListener:(event,callback)=>callbacks[event]=callback,
    createElement:()=>new Element(),
  };
  const confirms=[];
  const window={prompt:()=>promptText,confirm:message=>{confirms.push(message);return confirm;}};
  const script=fs.readFileSync(path.join(__dirname,'../static/admin/listening-history.js'),'utf8');
  vm.runInNewContext(script,{window,document,request,t:(key,fallback)=>fallback},{filename:'listening-history.js'});
  callbacks.DOMContentLoaded();
  return {elements,requests,confirms,get history(){return history;}};
}

test('Admin can inspect recorded titles without resetting any data',async()=>{
  const {elements,requests}=harness();
  await elements['listening-history-reload'].click();
  const options=elements['listening-history-item'].children;
  assert.equal(options.length,3);
  assert.match(options[1].textContent,/Benjamin/);
  assert.match(options[1].textContent,/16\/42/);
  assert.doesNotMatch(options[1].textContent,/erfasst/);
  assert.match(options[2].textContent,/3\/3 erfasst/);
  assert.equal(requests.filter(x=>x.url.endsWith('/reset')).length,0);
});

test('Admin title reset affects only the selected book and keeps success visible',async()=>{
  const state=harness();
  await state.elements['listening-history-reload'].click();
  state.elements['listening-history-item'].value=state.elements['listening-history-item'].children[1].value;
  await state.elements['listening-history-reset-item'].click();
  assert.equal(state.history.length,1);
  assert.equal(state.history[0].title,'Bibi');
  assert.match(state.elements['listening-history-status'].textContent,/zurückgesetzt/);
});

test('dangerous full reset requires typed phrase and confirmation',async()=>{
  for(const options of [{promptText:'no'},{confirm:false}]){
    const state=harness(options);
    await state.elements['listening-history-reset-all'].click();
    assert.equal(state.history.length,2);
    assert.equal(state.requests.filter(x=>x.url.endsWith('/reset')).length,0);
  }
  const state=harness();
  await state.elements['listening-history-reset-all'].click();
  assert.equal(state.history.length,0);
  assert.equal(state.requests.filter(x=>x.url.endsWith('/reset')).length,1);
});

test('failed reset leaves history and reports an error without success',async()=>{
  const state=harness({requestFails:true});
  await state.elements['listening-history-reset-all'].click();
  assert.equal(state.history.length,2);
  const message=state.elements['listening-history-status'];
  assert.equal(message.dataset.state,'error');
  assert.match(message.textContent,/server rejected reset/);
});

test('search filter narrows large listening history without deleting records',async()=>{
  const state=harness();
  await state.elements['listening-history-reload'].click();
  state.elements['listening-history-filter'].value='bibi';
  state.elements['listening-history-filter'].listeners.input();
  const choices=state.elements['listening-history-item'].children;
  assert.equal(choices.length,2);
  assert.match(choices[1].textContent,/Bibi/);
  assert.equal(state.history.length,2);
});

test('history and resets follow the selected profile',async()=>{
  const flush=()=>new Promise(resolve=>setImmediate(resolve));
  const state=harness({profiles:[{id:'kid-1',name:'Mia'},{id:'kid-2',name:'Ben'}]});
  await state.elements['listening-history-reload'].click();
  const picker=state.elements['listening-history-profile'];
  assert.deepEqual(picker.children.map(option=>option.value),['','kid-1','kid-2']);
  assert.equal(picker.value,'');
  assert.equal(state.requests.at(-1).url,'/api/admin/listening-history?profile=');
  picker.value='kid-2';
  picker.listeners.change();
  await flush();await flush();
  assert.equal(state.requests.at(-1).url,'/api/admin/listening-history?profile=kid-2');
  assert.equal(picker.value,'kid-2');
  await state.elements['listening-history-reset-all'].click();
  const reset=state.requests.filter(x=>x.url.endsWith('/reset'));
  assert.equal(reset.length,1);
  assert.equal(reset[0].body.profile,'kid-2');
  assert.match(state.confirms.at(-1),/^Ben\n/);
});
