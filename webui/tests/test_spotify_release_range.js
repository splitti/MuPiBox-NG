'use strict';
// "Episode from/to" counts the number in the titles, or the release order.
const assert = require('node:assert');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const source = fs.readFileSync(path.join(__dirname, '../static/admin/admin.js'), 'utf8');
const from = source.indexOf('function spotifyReleaseNumbers(');
const context = {};
vm.runInNewContext(source.slice(from, source.indexOf('\n}\n', from) + 3) + ';this.count=spotifyReleaseNumbers;', context);
const count = names => {
  const items = names.map((name, index) => Array.isArray(name) ? { id: String(index), name: name[0], release_date: name[1] } : { id: String(index), name });
  const { byTitle, numbers } = context.count(items);
  return { byTitle, numbers: items.map(item => numbers.get(item.id)) };
};
const same = (got, byTitle, numbers) => assert.deepStrictEqual(JSON.parse(JSON.stringify(got)), { byTitle, numbers });

same(count(['Folge 12: Der Wald', 'Folge 2: Das Haus', '003/Die Reise', 'Teil 4', '5 - Am Meer']), true, [12, 2, 3, 4, 5]);
same(count(['Folge 1', 'Folge 2', 'Folge 3', 'Folge 4', 'Das Beste']), true, [1, 2, 3, 4, 0]);
same(count(['Avsnitt 7', 'Épisode 8', 'Deel 9']), true, [7, 8, 9]);
// A year or a number inside a word is no episode.
same(count([['1984', '2001-05-01'], ['Best of 2010', '2010'], ['Abteil 3', '1999-01-01']]), false, [2, 3, 1]);
same(count([['Neu', '2020'], ['Ohne Datum', ''], ['Alt', '1990-01-01']]), false, [2, 3, 1]);
same(count([]), false, []);
console.log('spotify release range: ok');
