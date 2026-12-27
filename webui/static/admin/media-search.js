// Parents decide per child profile which provider catalogues the search on
// the display may ask. Without a tick it only searches the own media.
(function(){
 const NAMES={spotify:'Spotify',radio:'Radio',podcast:'Podcasts','ard-sounds':'ARD Sounds',jellyfin:'Jellyfin',audiobookshelf:'Audiobookshelf','music-assistant':'Music Assistant',tidal:'TIDAL'};
 function element(tag,props={},children=[]){const node=Object.assign(document.createElement(tag),props);node.append(...children);return node}
 const status=text=>{document.getElementById('media-search-status').textContent=text};
 function row(profile,catalogs){
  const boxes=catalogs.map(c=>element('input',{type:'checkbox',value:c.id,checked:(profile.catalogs||[]).includes(c.id)}));
  async function save(){
   try{
    await request('/api/admin/media-search/catalogs',{method:'PUT',body:JSON.stringify({profile:profile.id,
     catalogs:boxes.filter(b=>b.checked).map(b=>b.value)})});
    status(t('media_search_saved','Saved.'));
   }catch(error){status(error.message);await load()}
  }
  boxes.forEach(b=>{b.onchange=()=>void save()});
  return element('div',{},[element('p',{},[element('strong',{textContent:profile.id?profile.name:t('media_search_no_profile','Without a child profile')})]),
   element('div',{className:'toolbar'},boxes.map((b,i)=>element('label',{className:'toggle'},[b,element('span',{textContent:
    (NAMES[catalogs[i].id]||catalogs[i].id)+(catalogs[i].ready?'':' ('+t('media_search_not_set_up','not set up')+')')})])))]);
 }
 async function load(){
  const list=document.getElementById('media-search-list');
  try{
   const data=await request('/api/admin/media-search/catalogs');
   list.replaceChildren(...(data.profiles||[]).map(p=>row(p,data.catalogs||[])));
   status('');
  }catch(error){list.replaceChildren();status(error.message)}
 }
 const section=document.getElementById('media-search-catalogs');
 section.addEventListener('toggle',()=>{if(section.open)void load()});
})();
