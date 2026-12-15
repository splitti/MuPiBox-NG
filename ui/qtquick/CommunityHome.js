.pragma library

// Community-app groups use an existing Admin category when its name clearly
// describes that group. Do not merge by contents alone: a category called
// "Malbuch" must not silently become the generic Creative Apps category.
function normalizeCategoryName(name) {
    return String(name || "").toLowerCase().replace(/[_\-]+/g, " ")
        .replace(/\s+/g, " ").trim()
}

function matchesGroup(category, groupId) {
    var names = {
        "community-games": ["spiele", "games", "community games", "community spiele"],
        "community-creative": [
            "creative", "creative apps", "creativity", "kreativ",
            "kreative apps", "kreativ apps", "kreativbereich",
            "kreative anwendungen"
        ],
        "community-learning": ["lernen", "lern apps", "lernapps", "learning", "learning apps"],
        "community-tools": ["werkzeuge", "tools", "tool apps"],
        "community-other": ["weitere apps", "more apps", "sonstige apps", "other apps"]
    }
    var accepted = names[groupId] || []
    if (accepted.length === 0) return false
    var candidates = [category.id]
    var labels = category.labels || {}
    for (var language in labels) {
        if (Object.prototype.hasOwnProperty.call(labels, language))
            candidates.push(labels[language])
    }
    for (var i = 0; i < candidates.length; ++i) {
        if (accepted.indexOf(normalizeCategoryName(candidates[i])) !== -1) return true
    }
    return false
}

// Preserve Admin category order, row order, identity and metadata. Appending
// the plugin row after the configured rows shows Malbuch, then FotoSpaß.
// A group without a matching Admin category keeps its fallback Home section.
function mergeCategories(configured, community, groupTargets, appTargets) {
    var merged = (configured || []).slice()
    var groups = community || []
    groupTargets = groupTargets || {}
    appTargets = appTargets || {}
    function find(id) { return merged.findIndex(c => c.id === id) }
    function append(group, destination, rows) {
        if (destination < 0) {
            var fallback = Object.assign({}, group, {rows: rows})
            merged.push(fallback)
        } else {
            var category = merged[destination]
            merged[destination] = Object.assign({}, category, {rows: (category.rows || []).concat(rows)})
        }
    }
    for (var i = 0; i < groups.length; ++i) {
        var group = groups[i]
        var target = groupTargets[group.id]
        var destination = target ? find(target) : -1
        if (destination < 0 && target !== group.id) {
            destination = merged.findIndex(c => matchesGroup(c, group.id))
        }
        var partitions = {}
        for (var row of group.rows || []) {
            var items = row.items || []
            for (var item of items) {
                var assigned = item.plugin_id && appTargets[item.plugin_id]
                var index = assigned ? find(assigned) : -1
                // A deleted target falls back to the group, never drops an app.
                if (index < 0) index = destination
                var key = String(index)
                if (!partitions[key]) partitions[key] = []
                partitions[key].push(item)
            }
        }
        for (var key in partitions) {
            var index = Number(key)
            // Keep stable row IDs and preserve the original source-group metadata.
            append(group, index, [{id:group.id, items:partitions[key]}])
        }
    }
    return merged
}

// The ordinary category editor remains the source of configured category
// order. Saved slots only position automatic groups relative to that order.
// Hidden/empty categories must be filtered AFTER applying these slots.
function orderCategories(categories, configured, order) {
    if (!order || !order.length) return categories
    var actual = (configured || []).filter(c => c.id !== "__favorites")
    var actualIDs = actual.map(c => c.id)
    var byID = Object.create(null)
    for (var c of categories) byID[c.id] = c
    var out = [], seen = Object.create(null), cursor = 0
    function add(id) { if (byID[id] && !seen[id]) {out.push(byID[id]);seen[id]=true} }
    for (var id of order) {
        if (actualIDs.indexOf(id) >= 0) {
            if (cursor < actual.length) add(actual[cursor++].id)
        } else add(id)
    }
    while (cursor < actual.length) add(actual[cursor++].id)
    for (var c of categories) add(c.id)
    return out
}

// The category subtitles and automatic group headings share the same locale
// map. App identity stays stable; the name is a presentation-only label.
function categoryLabels(category) {
    var labels = {
        games:{de:"Spiele",en:"Games",es:"Juegos",fr:"Jeux",it:"Giochi",nl:"Spellen",sv:"Spel"},
        creative:{de:"Kreativ",en:"Creative",es:"Creatividad",fr:"Créatif",it:"Creatività",nl:"Creatief",sv:"Kreativt"},
        learning:{de:"Lernen",en:"Learning",es:"Aprendizaje",fr:"Apprentissage",it:"Apprendimento",nl:"Leren",sv:"Lärande"},
        tools:{de:"Werkzeuge",en:"Tools",es:"Herramientas",fr:"Outils",it:"Strumenti",nl:"Hulpmiddelen",sv:"Verktyg"},
        other:{de:"Weitere Apps",en:"More apps",es:"Más aplicaciones",fr:"Autres applications",it:"Altre app",nl:"Meer apps",sv:"Fler appar"}
    }
    return labels[category] || labels.other
}
function appTitle(app, language) {
    if (app.id === "community.mupi-weather")
        return String(language || "de").toLowerCase().split("-")[0] === "de" ? "MuPi Wetter" : "MuPi Weather"
    return app.name
}
