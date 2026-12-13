import QtQuick
import QtTest
import "../CommunityHome.js" as CommunityHome

TestCase {
    id: testCase
    name: "HomeScrollStability"
    when: windowShown
    width: 800
    height: 480

    Item {
        id: root
        anchors.fill: parent
        property bool networkOnline: true
        property bool internetOnline: true
        property bool spotifyReady: true
        property bool audibleReady: true
        property var categories: []
        property var touchPlugins: []
        property var communityCategoryTargets: ({})
        property var communityAppTargets: ({})
        property var homeCategoryOrder: []
        onHomeCategoryOrderChanged: root.refreshHomeVisibleCategories(true)
        function pluginHomeCategories() {
            var categories=[]
            for (var i=0;i<root.touchPlugins.length;i++) {
                var app=root.touchPlugins[i]
                if (app.category==="learning" || app.category==="creative") {
                    categories.push({id:"community-"+app.category,rows:[{items:[{id:app.id,requires:"offline"}]}]})
                }
            }
            return categories
        }
        onTouchPluginsChanged: root.refreshHomeVisibleCategories(true)
        property var homeVisibleCategories: []
        property string homeVisibleCategoryIDs: ""
        onCategoriesChanged: root.refreshHomeVisibleCategories(true)
        onNetworkOnlineChanged: root.refreshHomeVisibleCategories(false)
        onInternetOnlineChanged: root.refreshHomeVisibleCategories(false)
        onSpotifyReadyChanged: root.refreshHomeVisibleCategories(false)
        onAudibleReadyChanged: root.refreshHomeVisibleCategories(false)
        function categoryItems(category) {
            var result = []
            var rows = category && category.rows ? category.rows : []
            for (var rowIndex = 0; rowIndex < rows.length; ++rowIndex) {
                var items = rows[rowIndex].items || []
                for (var itemIndex = 0; itemIndex < items.length; ++itemIndex) {
                    if (root.itemAvailable(items[itemIndex]) || root.providerLocked(items[itemIndex])) result.push(items[itemIndex])
                }
            }
            return result
        }
        function itemAvailable(item) {
            if (item.requires === "spotify") return networkOnline && spotifyReady
            return true
        }
        function providerLocked(item) {
            return item.requires === "spotify"
        }
        // Must match App.qml; cmd/mupibox/build_test.go compares the exact
        // functions to prevent test drift.
        function refreshHomeVisibleCategories(contentChanged) {
            var next = CommunityHome.mergeCategories(root.categories, root.pluginHomeCategories(), root.communityCategoryTargets, root.communityAppTargets)
            next = CommunityHome.orderCategories(next, root.categories, root.homeCategoryOrder)
            next = next.filter(function(c) { return root.categoryItems(c).length > 0 })
            var IDs = next.map(function(c) { return String(c.id || "") }).join("|") +
                "|"+root.touchPlugins.map(function(p){return p.id+":"+p.category}).join(",")
            // Transient Spotify/network status changes must not replace an
            // equivalent ListView model, or a user's scroll position gets lost.
            if (!contentChanged && IDs === root.homeVisibleCategoryIDs) return
            var priorY = homeListView.contentY
            var preserveY = homeListView.count > 0 && priorY > 0
            root.homeVisibleCategoryIDs = IDs
            root.homeVisibleCategories = next
            if (preserveY) {
                // Even real admin edits may replace the model. Restore the
                // viewport after Qt Quick recalculates delegate geometry.
                Qt.callLater(function() {
                    if (homeListView.count === 0) return
                    var maxY = Math.max(0, homeListView.contentHeight - homeListView.height + homeListView.bottomMargin)
                    homeListView.contentY = Math.min(priorY, maxY)
                })
            }
        }
        ListView {
            id: homeListView
            anchors.fill: parent
            model: root.homeVisibleCategories
            spacing: 8
            delegate: Item { width: homeListView.width; height: 140 }
        }
    }

    function init() {
        root.networkOnline = true
        root.internetOnline = true
        root.spotifyReady = true
        root.audibleReady = true
        var data = []
        for (var i = 0; i < 12; i++)
            data.push({id:"cat" + i, rows:[{items:[{requires:"spotify", id:"item" + i}]}]})
        root.touchPlugins = []
        root.homeCategoryOrder = []
        root.communityCategoryTargets = ({})
        root.communityAppTargets = ({})
        root.categories = data
        tryCompare(homeListView, "count", 12)
        homeListView.contentY = 360
        wait(30)
        verify(Math.abs(homeListView.contentY - 360) < 5)
    }

    function test_statusChangesPreserveHomeScroll() {
        var originalModel = root.homeVisibleCategories
        root.spotifyReady = false
        root.internetOnline = false
        root.networkOnline = false
        wait(30)
        compare(root.homeVisibleCategories, originalModel)
        compare(homeListView.count, 12)
        verify(Math.abs(homeListView.contentY - 360) < 5)
        root.spotifyReady = true
        root.internetOnline = true
        root.networkOnline = true
        wait(30)
        compare(root.homeVisibleCategories, originalModel)
        verify(Math.abs(homeListView.contentY - 360) < 5)
    }

    function test_pluginCategoriesRetainViewport() {
        // Installed app metadata changes the model signature without
        // forcing the viewport to jump to the first row.
        root.touchPlugins = [{id:"community.example",category:"learning"}]
        tryCompare(homeListView,"count",13)
        wait(30)
        verify(Math.abs(homeListView.contentY-360)<5)
    }

    function test_orderedAutomaticCategoryRetainsViewport() {
        root.touchPlugins = [{id:"community.example",category:"learning"}]
        tryCompare(homeListView,"count",13)
        root.homeCategoryOrder = ["community-learning", "cat0", "cat1"]
        tryCompare(root.homeVisibleCategories[0], "id", "community-learning")
        compare(root.homeVisibleCategories[1].id,"cat0")
        wait(60)
        verify(Math.abs(homeListView.contentY-360)<5)
    }

    function test_creativeAppsReuseAdminCategory() {
        root.categories = [
            {id:"my-creative", labels:{de:"Creative Apps"},
             rows:[{id:"malbuch",items:[{id:"coloring",kind:"coloring-book-app"}]}]}
        ]
        root.touchPlugins = [{id:"fotospass",category:"creative"}]
        tryCompare(homeListView,"count",1)
        compare(root.homeVisibleCategories[0].id,"my-creative")
        compare(root.homeVisibleCategories[0].rows.length,2)
        compare(root.categoryItems(root.homeVisibleCategories[0])[0].id,"coloring")
        compare(root.categoryItems(root.homeVisibleCategories[0])[1].id,"fotospass")
        compare(root.categories[0].rows.length,1) // Admin model is not mutated.
    }

    function test_emptyCreativeAdminCategoryGetsApp() {
        root.categories = [{id:"apps",labels:{en:"Creative Apps"},rows:[]}]
        root.touchPlugins = [{id:"fotospass",category:"creative"}]
        tryCompare(homeListView,"count",1)
        compare(root.homeVisibleCategories[0].id,"apps")
        compare(root.categoryItems(root.homeVisibleCategories[0]).length,1)
    }

    function test_otherCategoriesStaySeparate() {
        root.categories = [
            {id:"music",labels:{de:"Musik"},rows:[{items:[{id:"track"}]}]}
        ]
        root.touchPlugins = [{id:"fotospass",category:"creative"}]
        tryCompare(homeListView,"count",2)
        compare(root.homeVisibleCategories[1].id,"community-creative")
    }

    function test_realContentChangeRetainsViewport() {
        var next = root.categories.slice()
        next.push({id:"cat12", rows:[{items:[{requires:"spotify", id:"item12"}]}]})
        root.categories = next
        tryCompare(homeListView, "count", 13)
        wait(60)
        verify(Math.abs(homeListView.contentY - 360) < 5)
    }
}
