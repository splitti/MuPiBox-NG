import QtQuick
import QtTest
import ".." as Ui

TestCase {
    id: screen
    name: "ClassicSymbolRail"
    width: 800
    height: 480
    visible: true
    when: windowShown

    Ui.App {
        id: app
        anchors.fill: parent
        apiCandidates: ["http://127.0.0.1:1"]
    }

    function categories(count) {
        const result = []
        for (let i = 0; i < count; ++i) {
            const id = "category-" + i
            const items = [1, 2].map(n => ({id: id + n, title: id + n, offline_available: true}))
            result.push({id: id, labels: {de: id}, rows: [{id: id, items: items}]})
        }
        return result
    }

    function test_headerAndScrollingRails() {
        app.classicHome = true
        app.mediaSearchEnabled = true
        app.categories = categories(4)
        app.refreshHomeVisibleCategories(true)
        const slot = findChild(app, "classic-header-slot")
        const bar = findChild(app, "classic-symbol-bar")
        const covers = findChild(app, "classic-cover-strip")
        const search = findChild(app, "media-search-button")
        verify(slot && bar && covers && search)
        tryCompare(bar, "parent", slot)
        compare(bar.count, 4)
        verify(bar.x + slot.x + bar.width < search.x)
        verify(slot.x >= 60)
        tryVerify(() => !!bar.itemAtIndex(3))
        const first = bar.itemAtIndex(0)
        const last = bar.itemAtIndex(3)
        verify(first && last)
        mouseClick(last, last.width / 2, last.height / 2)
        tryCompare(last, "selected", true)
        verify(!first.selected)
        tryCompare(covers, "count", 2)
        covers.currentIndex = 1
        mouseClick(first, first.width / 2, first.height / 2)
        tryCompare(covers, "currentIndex", 0)
        mouseClick(last, last.width / 2, last.height / 2)
        tryCompare(last, "selected", true)

        // Open and dismiss the real search overlay and the home-only corner
        // gesture. No power action is selected.
        mouseClick(search, search.width / 2, search.height / 2)
        tryCompare(slot, "visible", false)
        app.mediaSearchEnabled = false
        tryCompare(bar, "parent", slot)
        const statusBar = findChild(app, "global-status-bar")
        app.parentHoldMs = 100
        mousePress(statusBar, 22, statusBar.height / 2)
        tryCompare(app, "displayPowerMenuOpen", true)
        mouseRelease(statusBar, 22, statusBar.height / 2)
        app.displayPowerMenuOpen = false
        app.openCategory("category-3")
        tryCompare(bar, "visible", false)
        verify(!slot.visible)
        app.categoryBack()
        tryCompare(bar, "parent", slot)
        tryVerify(() => bar.itemAtIndex(3)?.selected)

        for (const n of [6, 7, 8]) {
            app.categories = categories(n)
            app.refreshHomeVisibleCategories(true)
            tryCompare(bar, "count", n)
            tryCompare(bar, "parent", slot)
            tryVerify(() => !!bar.itemAtIndex(n - 1))
            const endTab = bar.itemAtIndex(n - 1)
            verify(endTab.width >= 44)
            mouseClick(endTab, endTab.width / 2, endTab.height / 2)
            tryCompare(endTab, "selected", true)
        }
        tryVerify(() => covers.cardWidth > covers.width / 3)
        app.categories = categories(9)
        app.refreshHomeVisibleCategories(true)
        tryCompare(bar, "count", 9)
        verify(bar.parent !== slot)
        compare(bar.orientation, ListView.Vertical)
        verify(bar.x + bar.width < covers.x)

        app.categories = categories(24)
        app.refreshHomeVisibleCategories(true)
        tryCompare(bar, "count", 24)
        for (const position of ["left", "right", "above", "below"]) {
            app.classicSymbolRail = position
            const vertical = position === "left" || position === "right"
            tryCompare(bar, "orientation", vertical ? ListView.Vertical : ListView.Horizontal)
            verify(vertical ? bar.contentHeight > bar.height : bar.contentWidth > bar.width, position)
            if (position === "left") verify(bar.x + bar.width < covers.x)
            if (position === "right") verify(covers.x + covers.width < bar.x)
            if (position === "above") verify(bar.y + bar.height < covers.y)
            if (position === "below") verify(covers.y + covers.height < bar.y)
            bar.positionViewAtEnd()
            tryVerify(() => !!bar.itemAtIndex(23))
            const target = bar.itemAtIndex(23)
            mouseClick(target, target.width / 2, target.height / 2)
            tryCompare(target, "selected", true)
            bar.positionViewAtBeginning()
        }
        app.classicSymbols = {"category-1":"book"}
        tryCompare(bar, "count", 1)
        tryCompare(bar, "parent", slot)
        app.classicSymbolRailOnly = true
        verify(bar.parent !== slot)
        app.classicSymbolRailOnly = false
        app.classicSymbols = {"category-0":"book","category-1":"music","category-2":"radio","category-3":"game"}
        tryCompare(bar, "parent", slot)
        // Recessed portrait bezels and optional status indicators can leave
        // too little space even for four. Exercise the exact fit threshold.
        slot.width = 187
        verify(bar.parent !== slot)
        slot.width = 188
        tryCompare(bar, "parent", slot)
        // Explicit visibility is independent of assigned symbols. Empty
        // categories are filtered before the Classic rail receives them.
        app.categories = categories(4).concat([{id:"empty-category",labels:{de:"Leer"},rows:[]}])
        app.refreshHomeVisibleCategories(true)
        app.classicHiddenCategories = {"category-1":true,"category-3":true}
        tryCompare(bar, "count", 2)
        app.classicHiddenCategories = {"category-1":true}
        tryCompare(bar, "count", 3)
        app.classicHiddenCategories = ({})
        app.classicSymbols = {"category-0":"book"}
        tryCompare(bar, "count", 4)
        app.classicHome = false
        tryVerify(() => !findChild(app, "classic-symbol-bar"))
        verify(findChild(app, "home-list-view").visible)
    }
}
