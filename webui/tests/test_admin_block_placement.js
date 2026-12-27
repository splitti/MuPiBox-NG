// Every settings block sits on one menu page. A block that no page claims is
// shown below all pages of its view.
const assert=require('assert'),fs=require('fs'),path=require('path');
const root=path.join(__dirname,'..','static','admin');
const js=fs.readFileSync(path.join(root,'admin.js'),'utf8');
const tab=id=>js.split('\n').filter(line=>line.includes("{id:'"+id+"',"));
const claims=(id,key)=>tab(id).some(line=>line.includes("'"+key+"'"));
assert(claims('general','box_language_title'),'box language belongs to General');
assert(!claims('app','box_language_title'),'the app page is for the smartphone app only');
assert(claims('display','display_output_title'),'screen choice belongs to Display & Touch');
assert(claims('plugins','statusbar_title'),'status bar apps belong to Community apps');
assert(claims('controls','#gpio-inventory-section'),'GPIO list belongs to Buttons');
console.log('admin block placement OK');
