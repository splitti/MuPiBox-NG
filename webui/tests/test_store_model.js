const test=require('node:test'),assert=require('assert');
const store=require('../static/admin/store-model.js');
const newer=(a,b)=>a===b?0:a>b?1:-1;
const on={version:'1.0.0',enabled:true,runtime:'web'};
test('one state and one main action per card',()=>{
  const cases=[
    ['not installed',{entry:{version:'1.0.0'},official:true},'available','install'],
    ['needs newer box',{entry:{version:'2.0.0',incompatible:true},official:true},'incompatible',''],
    ['only the update needs a newer box',{entry:{version:'2.0.0',incompatible:true},local:on,official:true},'enabled','open'],
    ['disabled and the update needs a newer box',{entry:{version:'2.0.0',incompatible:true},local:{...on,enabled:false},official:true},'disabled','enable'],
    ['installed version still fits',{entry:{version:'1.0.0',incompatible:true},local:on,official:true},'enabled','open'],
    ['update',{entry:{version:'2.0.0'},local:on,official:true},'update','update'],
    ['failed update stays offered',{entry:{version:'2.0.0'},local:on,official:true,job:{state:'failed'}},'error','update'],
    ['running update',{entry:{version:'2.0.0'},local:on,official:true,job:{state:'running'}},'updating',''],
    ['waiting update',{entry:{version:'2.0.0'},local:on,official:true,job:{state:'waiting'}},'updating',''],
    ['not set up',{entry:{version:'1.0.0'},local:{...on,enabled:false,needs_setup:true},official:true},'setup','setup'],
    ['disabled',{entry:{version:'1.0.0'},local:{...on,enabled:false},official:true},'disabled','enable'],
    ['qt app cannot open in the browser',{entry:{version:'1.0.0'},local:{...on,runtime:'qtquick-scene'},official:true},'enabled',''],
    ['only installed from a file',{entry:on,local:on,official:false},'enabled','open'],
  ];
  for(const [name,input,state,action] of cases){
    assert.deepStrictEqual(store.cardState({newer,...input}),{state,action},name);
  }
});
test('old group keys and apps for parts of the box',()=>{
  assert.deepStrictEqual(store.groupsOf({storeCategories:['music','learning']}),['streaming','learning']);
  assert.deepStrictEqual(store.groupsOf({storeCategories:['information']}),['tools']);
  assert.deepStrictEqual(store.groupsOf({storeCategories:['entertainment']}),['other']);
  assert.deepStrictEqual(store.groupsOf({category:'games'}),['games']);
  assert.deepStrictEqual(store.groupsOf({category:'nonsense'}),['other']);
  assert.deepStrictEqual(store.groupsOf({storeCategories:['tools']},{permissions:['wled']}),['smart-home']);
  assert.deepStrictEqual(store.groupsOf({storeCategories:['audiobooks'],permissions:['audiobookshelf']}),['audiobooks']);
});
test('setup leads to the settings',()=>{
  assert.deepStrictEqual(store.setupRoute({permissions:['wled']}),['smart-home','']);
  assert.deepStrictEqual(store.setupRoute({permissions:['controller','links']}),['providers','links']);
  assert.strictEqual(store.setupRoute({permissions:['storage']}),null);
});
