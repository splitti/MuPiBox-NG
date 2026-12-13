'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');

class Element {
 constructor(tag){
  this.tag=tag;this.children=[];this.hidden=false;this.disabled=false;this._value='';
  this.classList={add:()=>{},remove:()=>{}};
  this.style={};
 }
 append(...children){this.children.push(...children)}
 replaceChildren(...children){this.children=[...children];if(this.tag==='select')this._value=''}
 setAttribute(name,value){this[name]=value}
 get options(){return this.children}
 get value(){return this._value||((this.tag==='select'&&this.children[0])?this.children[0].value:'')}
 set value(v){this._value=v}
 click(){if(this.onclick)this.onclick()}
}

(async()=>{
 const html=fs.readFileSync(path.resolve(__dirname,'../static/admin/index.html'),'utf8');
 const admin=fs.readFileSync(path.resolve(__dirname,'../static/admin/admin.js'),'utf8');
 const source=fs.readFileSync(path.resolve(__dirname,'../static/admin/local-upload.js'),'utf8');
 assert(html.includes('/admin/local-upload.js'),'upload module must be loaded by Admin');
 assert(admin.includes('grid.append(localMediaToolPanels(row))'),'existing local source exposes compact cover and uploader panels');
 assert(admin.includes('details.append(uploader)'),'source wizard has an uploader');

 const requests=[],transfers=[],messages=[];
 const context={
  document:{createElement:tag=>new Element(tag)},
  window:{prompt:()=> 'Neuer Ordner'},
  localDirectories:[{path:'Hörspiele',name:'Hörspiele'}],
  t:(_key,fallback)=>fallback,
  showLogin:()=>{throw new Error('unexpected login')},
  message:txt=>messages.push(txt),
  request:async(url,opts={})=>{
   requests.push({url,opts});
   if(url.endsWith('/upload/folders'))return {path:'Hörspiele/Neuer Ordner'};
   if(url.endsWith('/local-directories'))return {directories:[{path:'Hörspiele',name:'Hörspiele'},{path:'Hörspiele/Neuer Ordner',name:'Neuer Ordner'}]};
   if(url.endsWith('/rescan'))return {directories:[],folders:1};
   throw new Error('unexpected request '+url);
  },
  XMLHttpRequest:class{
   constructor(){this.upload={}}
   open(method,url){this.method=method;this.url=url}
   setRequestHeader(){}
   send(file){
    transfers.push({method:this.method,url:this.url,file:file.name});
    if(this.upload.onprogress)this.upload.onprogress({lengthComputable:true,loaded:file.size,total:file.size});
    this.status=file.name==='duplicate.mp3'?409:201;
    this.responseText=this.status===409?'{"error":"file already exists"}':'{"name":"'+file.name+'"}';
    this.onload();
   }
  }
 };
 vm.createContext(context);
 const factory=vm.runInContext(source+'\nlocalMediaUploadPanel',context);
 let selectedFolder='';
 const panel=factory('Hörspiele',v=>selectedFolder=v);
 const select=panel.children.flatMap(e=>e.children).find(e=>e.className==='local-upload-folder');
 assert.equal(select.value,'Hörspiele','selected media folder is the upload destination');
 const picker=panel.children.find(e=>e.tag==='input'&&e.type==='file');
 const results=panel.children.find(e=>e.tag==='ul');
 picker.files=[{name:'track.mp3',size:10},{name:'duplicate.mp3',size:20},{name:'notes.pdf',size:100}];
 picker.onchange();
 for(let i=0;i<12;i++)await new Promise(resolve=>setImmediate(resolve));
 assert.equal(transfers.length,2,'only supported audio formats reach backend');
 assert(transfers.every(x=>x.url.includes('path=H%C3%B6rspiele')),'folder path is encoded');
 assert.equal(requests.filter(x=>x.url.endsWith('/rescan')).length,1,'scan once after batch');
 assert(results.children.some(e=>e.textContent.includes('file already exists')),'duplicate reported per file');
 assert(results.children.some(e=>e.textContent.includes('256 MiB')),'invalid file type reported');
 assert(messages.length===1,'successful batch shown to user');

 const locked=factory('Hörspiele',null,'Hörspiele');
 const restricted=locked.children.flatMap(e=>e.children).find(e=>e.className==='local-upload-folder');
 assert(restricted.options.every(e=>e.value==='Hörspiele'||e.value.startsWith('Hörspiele/')),'existing media source must not upload outside its path');
 const folderButton=panel.children.find(e=>e.className==='local-upload-folder-actions').children[0];
 await folderButton.onclick();
 assert.equal(selectedFolder,'Hörspiele/Neuer Ordner','folder creation updates selected wizard path');
 assert.equal(select.value,selectedFolder);
 picker.files=[{name:'next.m4b',size:42}];picker.onchange();
 for(let i=0;i<12;i++)await new Promise(resolve=>setImmediate(resolve));
 assert(transfers.some(x=>x.url.includes('path=H%C3%B6rspiele%2FNeuer%20Ordner')),'nested folder passed to upload route');
 for(const locale of ['de','en','es','fr','it','nl','sv']){
  const data=JSON.parse(fs.readFileSync(path.resolve(__dirname,'../static/admin/locales',locale+'.json')));
  assert(data.local_upload_title&&data.local_upload_complete&&data.local_upload_new_folder,locale+' missing upload translations');
 }
 console.log('Local media upload UI: batch, progress, errors, nested folders and 7 locales OK');
})().catch(error=>{console.error(error);process.exitCode=1});
