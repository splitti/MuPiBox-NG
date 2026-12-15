// node --test ui/qtquick/tests/community-home.test.cjs
const test = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const vm = require('node:vm')
const path = require('node:path')

const directory = path.join(__dirname, '..')
const code = fs.readFileSync(path.join(directory, 'CommunityHome.js'), 'utf8')
    .replace(/^\.pragma library\s*/m, '')
const scope = {}
vm.createContext(scope)
vm.runInContext(code, scope)

const photo = {id: 'community-creative', rows: [{id: 'community-creative', items: [{id: 'photofun', kind: 'plugin-app'}]}]}

test('FotoSpaß is next to Malbuch in a custom Creative Apps category', () => {
    const admin = {id: 'category-42', labels: {de: 'Creative Apps'},
        rows: [{id: 'malbuch', items: [{id: 'coloring', kind: 'coloring-book-app'}]}]}
    const merged = scope.mergeCategories([admin], [photo])
    assert.equal(merged.length, 1)
    assert.equal(merged[0].id, admin.id)
    assert.deepEqual(Array.from(merged[0].rows.map(row => row.id)), ['malbuch', 'community-creative'])
    assert.equal(merged[0].rows[1].items[0].id, 'photofun')
    assert.equal(admin.rows.length, 1, 'Do not mutate Admin settings')
})

test('an empty matching category still receives its apps', () => {
    const merged = scope.mergeCategories([{id: 'creative', labels: {de: 'Kreative Apps'}, rows: []}], [photo])
    assert.equal(merged.length, 1)
    assert.equal(merged[0].rows.length, 1)
})

test('a category called Malbuch is not hijacked', () => {
    const merged = scope.mergeCategories([{id: 'malbuch', labels: {de: 'Malbuch'}, rows: []}], [photo])
    assert.equal(merged.length, 2)
    assert.equal(merged[1].id, 'community-creative')
})

test('without configured categories the community group remains visible', () => {
    const merged = scope.mergeCategories([], [photo])
    assert.equal(merged.length, 1)
    assert.equal(merged[0].id, 'community-creative')
})

test('Malbuch and games launch exclusively through Community-App cards', () => {
    const app = fs.readFileSync(path.join(directory, 'App.qml'), 'utf8')
    assert.doesNotMatch(app, /id: coloringTemplateGrid|id: pianoLayer|id: coverMemoryLoader|Games\.GamesMenu/)
    assert.match(app, /if \(mediaData.kind === "plugin-app"\)/)
    assert.match(app, /root\.launchTouchPluginFromElsewhere/)
})

test('community games are direct cards without a native launcher', () => {
 const app={id:'plugin-official.cover-memory',kind:'plugin-app',plugin_id:'official.cover-memory'}
 const group={id:'community-games',rows:[{id:'community-games',items:[app]}]}
 const configured={id:'kids',labels:{de:'Spiele'},rows:[]}
 const merged=scope.mergeCategories([configured],[group])
 assert.equal(merged.length,1)
 assert.equal(merged[0].rows[0].items[0],app)
 assert.equal(configured.rows.length,0)
 const standalone=scope.mergeCategories([],[group])
 assert.equal(standalone[0].rows[0].items[0],app)
})

test('group and individual assignment override defaults without duplicate apps',()=>{
 const groups=[{id:'community-games',rows:[{items:[{id:'a',plugin_id:'community.a'},{id:'b',plugin_id:'community.b'}]}]}]
 const categories=[{id:'music',rows:[]},{id:'stories',rows:[]}]
 const merged=scope.mergeCategories(categories,groups,{'community-games':'music'},{'community.b':'stories'})
 assert.equal(merged.length,2)
 assert.equal(merged[0].rows[0].items[0].id,'a')
 assert.equal(merged[1].rows[0].items[0].id,'b')
 assert.equal(categories[0].rows.length,0)
 const fallback=scope.mergeCategories(categories,groups,{'community-games':'deleted'},{'community.b':'deleted'})
 assert.equal(fallback[2].id,'community-games')
 assert.equal(fallback[2].rows[0].items.length,2)
})
test('automatic categories can be moved without overriding configured category order',()=>{
 const configured=[{id:'music'},{id:'radio'}]
 const groups=[...configured,{id:'community-games'},{id:'community-tools'}]
 assert.deepEqual(Array.from(scope.orderCategories(groups,configured,['community-games','radio','community-tools','music']),x=>x.id),['community-games','music','community-tools','radio'])
})

test('weather card title and category follow the box language', () => {
    const weather={id:'community.mupi-weather',name:'MuPi Wetter'}
    assert.equal(scope.appTitle(weather,'en-GB'),'MuPi Weather')
    assert.equal(scope.appTitle(weather,'de-DE'),'MuPi Wetter')
    assert.equal(scope.categoryLabels('learning').en,'Learning')
    assert.equal(scope.categoryLabels('learning').de,'Lernen')
    assert.equal(scope.appTitle({id:'community.other',name:'Other'},'en'),'Other')
    const qml=fs.readFileSync(path.join(directory,'App.qml'),'utf8')
    assert.match(qml,/subtitle:root.localized\(CommunityHome.categoryLabels\(category\)/)
})
