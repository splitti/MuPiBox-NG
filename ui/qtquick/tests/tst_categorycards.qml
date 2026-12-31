import QtQuick
import QtTest
import ".." as Ui

// Start view with one large picture per category, driven through the real App.
TestCase {
    id: screen
    name: "CategoryCards"
    width: 800
    height: 480
    visible: true
    when: windowShown

    property string picture: Qt.resolvedUrl("assets/community-play.png")

    Ui.App {
        id: app
        anchors.fill: parent
        apiCandidates: ["http://127.0.0.1:1"]
    }

    function categories(count) {
        const result = []
        for (let i = 0; i < count; ++i) {
            const id = "category-" + i
            const items = [1, 2, 3, 4, 5].map(n => ({id: id + n, title: id + n, offline_available: true}))
            result.push({id: id, labels: {de: "Kind " + i, en: "Kind " + i}, rows: [{id: id, items: items}],
                speech_source_type: "category", speech_source_ref: id})
        }
        return result
    }
    function show(list) {
        app.categories = list
        app.refreshHomeVisibleCategories(true)
    }
    function view() { return findChild(app, "classic-home") }
    function strip() { return findChild(app, "classic-cover-strip") }
    function tap(list, index) {
        tryVerify(() => !!list.itemAtIndex(index))
        const card = list.itemAtIndex(index)
        waitForRendering(app)
        mouseClick(card, card.width / 2, card.height / 2)
    }

    function init() {
        app.resetProfileNavigation()
        app.categoryCards = false
        app.classicHome = false
        app.categoryCardsLayout = "three"
        app.classicLayout = "stage"
        app.classicSymbols = ({})
        app.classicHiddenCategories = null
        app.groupCovers = ({})
        app.touchPlugins = []
        app.extras = ({})
        show(categories(8))
        // The loader removes the view of the test before a moment later.
        tryVerify(() => !view() && !findChild(app, "classic-symbol-bar"))
    }

    function test_offKeepsBothInterfaces() {
        tryVerify(() => !view())
        verify(findChild(app, "home-list-view").visible)
        compare(findChild(app, "home-list-view").count, 8)
        app.classicHome = true
        tryVerify(() => !!view())
        verify(!view().cards)
        compare(strip().count, 5)
        verify(findChild(app, "classic-symbol-bar").visible)
    }

    function test_layouts_data() {
        return [{tag: "three"}, {tag: "stage"}, {tag: "grid"}]
    }
    function test_layouts(data) {
        app.categoryCardsLayout = data.tag
        app.categoryCards = true
        show(categories(24))
        tryVerify(() => view() && view().visible)
        verify(!findChild(app, "home-list-view").visible)
        verify(!findChild(app, "classic-symbol-bar").visible)
        const list = data.tag === "grid" ? findChild(app, "classic-covers") : strip()
        verify(list.visible)
        compare(list.count, 24)
        // Large: at most three next to each other on the 800 pixel display.
        tryVerify(() => !!list.itemAtIndex(0))
        verify(list.itemAtIndex(0).width >= 250)
        list.positionViewAtEnd()
        tryVerify(() => !!list.itemAtIndex(23))
    }

    function test_twoCategoriesFillTheScreen() {
        app.categoryCards = true
        show(categories(2))
        tryVerify(() => strip() && strip().count === 2 && !!strip().itemAtIndex(1))
        function gapLeft() { return strip().itemAtIndex(0).mapToItem(strip(), 0, 0).x }
        function gapRight() {
            const right = strip().itemAtIndex(1)
            return strip().width - right.mapToItem(strip(), right.width, 0).x
        }
        function centered() { return strip().itemAtIndex(1) && gapLeft() >= 0 && Math.abs(gapLeft() - gapRight()) < 2 }
        tryVerify(centered)
        verify(strip().itemAtIndex(0).width > strip().width / 3 + 40)
        tap(strip(), 1)
        compare(app.activeCategoryId, "category-1")
        app.contextBarBack()
        tryVerify(centered)
    }

    function test_modernOpensTheCategoryAndComesBackToTheCard() {
        app.categoryCards = true
        tryVerify(() => view() && view().visible)
        strip().positionViewAtIndex(5, ListView.Beginning)
        tap(strip(), 6)
        compare(app.activeCategoryId, "category-6")
        compare(app.contextBarActive(), "category")
        compare(app.contextBarTitle(), "Kind 6")
        verify(!view().visible)
        app.contextBarBack()
        compare(app.activeCategoryId, "")
        tryVerify(() => view().visible && strip().currentIndex === 6)
        tryVerify(() => { const card = strip().itemAtIndex(6)
            return card && card.x >= strip().contentX - 1 && card.x + card.width <= strip().contentX + strip().width + 1 })
    }

    function test_classicShowsTheContentsInItsOwnLayout() {
        app.classicHome = true
        app.categoryCards = true
        app.classicLayout = "grid"
        tryVerify(() => view() && view().visible)
        tap(strip(), 1)
        compare(app.activeCategoryId, "category-1")
        verify(view().visible)
        verify(!view().cards)
        const covers = findChild(app, "classic-covers")
        tryVerify(() => covers.visible && covers.count === 5)
        verify(!strip().visible)
        verify(!findChild(app, "classic-symbol-bar").visible)
        app.contextBarBack()
        tryVerify(() => view().cards && strip().visible && strip().currentIndex === 1)
    }

    function test_stageOpensOnlyTheCardInTheMiddle() {
        app.categoryCardsLayout = "stage"
        app.categoryCards = true
        tryVerify(() => strip() && strip().count === 8)
        strip().currentIndex = 0
        tap(strip(), 1)
        compare(app.activeCategoryId, "")
        tryCompare(strip(), "currentIndex", 1)
        tryVerify(() => !strip().moving)
        wait(250)
        tap(strip(), 1)
        compare(app.activeCategoryId, "category-1")
        app.contextBarBack()
        tryCompare(strip(), "currentIndex", 1)
    }

    function test_hiddenCategoriesStayHiddenOnlyInClassic() {
        app.classicHiddenCategories = {"category-0": true}
        app.categoryCards = true
        app.classicHome = true
        tryVerify(() => view() && view().items.length === 7)
        compare(view().items[0].id, "category-1")
        app.classicHome = false
        tryVerify(() => view().items.length === 8)
    }

    function test_pictureOrder() {
        const list = categories(4)
        list[0].cover = screen.picture
        list[0].rows[0].items[0].cover = "/album.jpg"
        list[1].rows[0].items[0].cover = "/mupibox-logo.svg"
        list[1].rows[0].items[1].cover = "/second.jpg"
        list[1].rows[0].items[1].requires_internet = true
        show(list)
        app.categoryCards = true
        tryVerify(() => view() && view().items.length === 4)
        compare(String(view().items[0].picture), screen.picture)
        verify(String(view().items[1].picture).endsWith("/second.jpg"))
        compare(String(view().items[2].picture), "")
        const first = strip().itemAtIndex(0), third = strip().itemAtIndex(2)
        verify(first && third)
        tryCompare(findChild(first, "category-card-symbol"), "visible", false)
        verify(findChild(third, "category-card-symbol").visible)
    }

    function test_automaticAppGroup() {
        app.touchPlugins = [{id: "community.demo", name: "Demo", category: "games", runtime: "web", touch: true, enabled: true}]
        app.groupCovers = {"community-games": screen.picture}
        app.categoryCards = true
        app.refreshHomeVisibleCategories(true)
        tryVerify(() => view() && view().items.length === 9)
        const card = view().items[8]
        compare(card.id, "community-games")
        compare(String(card.picture), screen.picture)
        // The automatic group exists only on the display; its page was empty.
        app.openCategory("community-games")
        verify(findChild(app, "category-page").visible)
        verify(findChild(app, "category-page").contentHeight > 0)
        tryVerify(() => !!findChild(app, "category-shell-community-games"))
        verify(findChild(app, "category-shell-community-games").visible)
    }

    function test_symbolBarShowsOnlyOwnPictures() {
        const list = categories(2)
        list[0].cover = screen.picture
        list[1].rows[0].items[0].cover = screen.picture
        show(list)
        app.classicHome = true
        tryVerify(() => !!findChild(app, "classic-symbol-bar"))
        const bar = findChild(app, "classic-symbol-bar")
        tryVerify(() => bar.count === 2 && !!bar.itemAtIndex(1))
        tryCompare(findChild(bar.itemAtIndex(0), "classic-tab-picture"), "status", Image.Ready)
        compare(String(findChild(bar.itemAtIndex(1), "classic-tab-picture").source), "")
    }

    function test_startCategoryAndProfileChange() {
        app.categoryCards = true
        app.classicHome = true
        app.extras = {start_category: "category-3"}
        app.homeReady = true
        app.extrasLoaded = true
        app.startCategoryDone = false
        app.applyStartCategory()
        compare(app.activeCategoryId, "category-3")
        app.resetProfileNavigation()
        tryVerify(() => view().cards && view().visible)
    }

    function test_noCategories() {
        app.categoryCards = true
        show([])
        tryVerify(() => view() && view().items.length === 0)
        compare(strip().count, 0)
    }
}
