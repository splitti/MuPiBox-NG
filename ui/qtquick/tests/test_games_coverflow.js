// node --test ui/qtquick/tests/test_games_coverflow.js
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const folder = path.join(__dirname, "../game");
const modelSource = fs.readFileSync(path.join(folder, "GamesCoverflowModel.js"), "utf8");
const context = vm.createContext({});
vm.runInContext(modelSource.replace(/^\.pragma library\s*/m, ""), context);
const menu = fs.readFileSync(path.join(folder, "GamesMenu.qml"), "utf8");
const native = fs.readFileSync(path.join(folder, "GameTile.qml"), "utf8");
const community = fs.readFileSync(path.join(folder, "CommunityGameTile.qml"), "utf8");

test("native and community games share one ordered coverflow model", () => {
    const appA = {id:"four",cover:"assets/four.jpg",name:"4er-Reihe"};
    const lostNotes = {id:"official.mupi-lost-notes",cover:"assets/cover.jpg",name:"MuPi und die verlorenen Noten"};
    const cards = context.buildCards(true,true,[appA,lostNotes]);
    assert.deepEqual(Array.from(cards, x => x.kind), ["native","native","community","community"]);
    assert.deepEqual(Array.from(cards.slice(0,2), x => x.id), ["memory","cover-memory"]);
    assert.strictEqual(cards[2].app, appA);
    assert.strictEqual(cards[3].app, lostNotes);
    assert.deepEqual(Array.from(context.buildCards(true,true,[]), x => x.id), ["memory","cover-memory"]);
    assert.equal(appA.cover,"assets/four.jpg");
});

test("hidden native games do not leave empty gaps in the card strip", () => {
    const plugins=[{id:"four",name:"4er-Reihe"}];
    let cards = context.buildCards(false,true,plugins);
    assert.equal(cards.length,2);
    assert.equal(cards[0].id,"cover-memory");
    assert.strictEqual(cards[1].app,plugins[0]);
    cards=context.buildCards(false,false,[]);
    assert.equal(cards.length,0);
    cards=context.buildCards(false,false,plugins);
    assert.equal(cards.length,1);
    assert.equal(cards[0].kind,"community");
});

test("games menu uses the existing scroll-relative coverflow and centers boundary cards", () => {
    assert.match(menu,/ListView\s*\{/);
    assert.match(menu,/orientation:\s*ListView\.Horizontal/);
    assert.match(menu,/snapMode:\s*ListView\.SnapOneItem/);
    assert.match(menu,/highlightRangeMode:\s*ListView\.StrictlyEnforceRange/);
    assert.match(menu,/header:\s*Item\s*\{/);
    assert.match(menu,/footer:\s*Item\s*\{/);
    assert.match(menu,/CoverflowMotion\.distance\(/);
    assert.match(menu,/CoverflowMotion\.tilt\(/);
    assert.match(menu,/CoverflowMotion\.boundedDistance\(/);
    assert.match(menu,/cardSpacing:\s*-60/);
    assert.match(menu,/CoverflowMotion\.tilt\(cardFrame\.flowDistance\)\s*\*\s*0\.76/);
    assert.doesNotMatch(menu,/source:\s*"assets\/title-landscape\.jpg"/);
    assert.match(menu,/CoverflowMotion\.stacking\(/);
    assert.match(menu,/GamesCoverflowModel\.buildCards\(/);
    assert.match(menu,/onLaunch:\s*function\(app\)\s*\{\s*cardFrame\.choosePlugin\(app\)/);
    assert.match(menu,/gamesCarousel\.currentIndex = cardIndex/);
    assert.ok(!menu.includes("community-games-direct-launch"));
    assert.ok(!menu.includes("Column {"));
});

test("both game types keep cover art, full tile selection and a play control", () => {
    assert.match(menu,/GameTile\s*\{/);
    assert.match(menu,/CommunityGameTile\s*\{/);
    assert.match(native,/MouseArea\s*\{\s*anchors\.fill:\s*parent;\s*onClicked:\s*tile\.launch/);
    assert.match(native,/games-.*-play/);
    assert.match(community,/app\.cover\s*\|\|/);
    assert.match(community,/app\.icon\s*\|\|/);
    assert.match(community,/\/api\/plugin-apps\/assets\//);
    assert.match(community,/Image\.PreserveAspectFit/);
    assert.match(community,/opacity: coverImage.status === Image.Ready \? 0\.30 : 0/);
    assert.match(community,/onClicked:\s*tile\.launch\(tile\.app\)/);
});

test("Games menu reveals the selected wallpaper instead of a fixed title picture", () => {
    const app = fs.readFileSync(path.join(__dirname, "../App.qml"), "utf8");
    assert.match(app,/root\.gamesScreen === "menu" \|\|/);
    assert.match(app,/root\.pluginActive\(\)/);
    assert.doesNotMatch(menu,/Rectangle \{ anchors\.fill: parent; color: "#0D3850"/);
});
