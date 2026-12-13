const fs = require('node:fs');
const vm = require('node:vm');
const assert = require('node:assert/strict');
const file = fs.readFileSync('ui/qtquick/SourceProviders.js', 'utf8').replace(/^\.pragma library\s*$/m, '');
const source = {};
vm.runInNewContext(file, source);
for (const [provider, expected] of [
  ['local', 'local-media'], ['local-library', 'local-media'],
  ['nas', 'nas'], ['nas-library', 'nas'],
  ['spotify', 'spotify'], ['spotify-album', 'spotify'],
  ['audible', 'audible'], ['podcast', 'podcast'],
  ['ard-sounds', 'ard-sounds'], ['jellyfin', 'jellyfin'],
  ['music-assistant', 'music-assistant'],
  ['mixed-collection', ''], ['resume-list', ''], ['', '']
]) assert.equal(source.badgeForProvider(provider), expected, provider);
assert.equal(source.badgeForItem({provider:'mixed-collection'}), '');
assert.equal(source.badgeForItem({provider:'mixed-collection', playback_target:{provider:'nas-library'}}), 'nas');
assert.equal(source.badgeForItem({provider:'local-library'}), 'local-media');
assert.equal(source.badgeForItem({provider:'spotify'}), 'spotify');
assert.equal(source.badgeForItem({playback_target:{provider:'nas-library'}}), 'nas');
assert.equal(source.badgeForItem({browse_target:{provider:'spotify'}}), 'spotify');
assert.equal(source.badgeForItem({spotify_play_uri:'spotify:album:123'}), 'spotify');
assert.equal(source.badgeForPlayback(false, {provider:'nas'}, false), 'nas');
assert.equal(source.badgeForPlayback(false, {provider:'local'}, false), 'local-media');
assert.equal(source.badgeForPlayback(true, {provider:'local'}, false), 'spotify');
assert.equal(source.badgeForPlayback(false, null, true), 'radio');
assert.equal(source.badgeForPlayback(false, null, false), '');
console.log('Provider badge classification OK');

// Synthetic metadata only. Transport remains Music Assistant.
assert.equal(source.badgeForItem({provider:"music-assistant",browse_target:{provider:"music-assistant",source:"tidal--sample",uri:"tidal://album/1"}}),"tidal");
assert.equal(source.badgeForItem({provider:"music-assistant",playback_target:{provider:"music-assistant",source:"spotify--sample",uri:"spotify://track/1"}}),"spotify");
assert.equal(source.badgeForItem({external_provider:"music-assistant",external_source:"tidal"}),"tidal");
assert.equal(source.badgeForItem({provider:"music-assistant",browse_target:{provider:"music-assistant",source:"library",uri:"library://album/1"}}),"music-assistant");
assert.equal(source.musicAssistantBadge("spotify--sample","tidal://album/1"),"music-assistant");
assert.equal(source.musicAssistantBadge("unknown","spotify://album/1"),"spotify");
assert.equal(source.musicAssistantBadge("notspotify","library://album/1"),"music-assistant");
assert.equal(source.badgeForItem({provider:"mixed-collection"}),"");
console.log("Music Assistant origin badges OK");
