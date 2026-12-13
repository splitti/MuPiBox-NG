import QtQuick 2.15

// Static, low-cost per-theme decoration drawn between the flat background
// and the UI content (no shaders, no blur, no animation: a few dozen plain
// rectangles, only for the selected theme). Logical 800x480 canvas
// coordinates. Everything here stays subtle (low opacity) so it never
// competes with text or controls; content panels are opaque and cover it.
Item {
    id: backdrop
    anchors.fill: parent
    enabled: false

    property string decor: "none"
    property color accent: "#ffffff"
    property color accent2: "#ffffff"
    property color focusTint: "#ffffff"
    property color line: "#ffffff"
    property color card: "#000000"

    // Deterministic pseudo-random in [0,1) so the layout is stable across runs.
    function rnd(i, k) { var x = Math.sin(i * 127.1 + k * 311.7) * 43758.5453; return x - Math.floor(x) }

    // block-world: grass strip + scattered dirt/stone blocks
    Item {
        anchors.fill: parent
        visible: backdrop.decor === "blocks"
        Repeater {
            model: 36
            Rectangle {
                width: 16; height: 16
                x: Math.floor(backdrop.rnd(index, 1) * 50) * 16
                y: 40 + Math.floor(backdrop.rnd(index, 2) * 24) * 16
                color: index % 3 === 0 ? "#8A8A8A" : (index % 3 === 1 ? "#7A5A3A" : "#4E3B27")
                opacity: 0.22
            }
        }
        Rectangle { anchors.left: parent.left; anchors.right: parent.right; anchors.bottom: parent.bottom; height: 16; color: backdrop.accent; opacity: 0.85 }
        Repeater {
            model: 50
            Rectangle { x: index * 16; y: backdrop.height - 16 + (index % 2 === 0 ? 0 : 8); width: 16; height: 8; color: "#3E7F28"; opacity: 0.8 }
        }
    }

    // mupi-kids: confetti
    Item {
        anchors.fill: parent
        visible: backdrop.decor === "confetti"
        Repeater {
            model: 22
            Rectangle {
                property real s: 10 + backdrop.rnd(index, 3) * 14
                width: s; height: s
                radius: index % 2 === 0 ? s / 2 : s / 4
                rotation: index % 2 === 0 ? 0 : backdrop.rnd(index, 4) * 90
                x: backdrop.rnd(index, 1) * (backdrop.width - 24)
                y: backdrop.rnd(index, 2) * (backdrop.height - 24)
                color: index % 4 === 0 ? backdrop.accent : (index % 4 === 1 ? backdrop.accent2 : (index % 4 === 2 ? "#5CF0A0" : "#FFFFFF"))
                opacity: 0.28
            }
        }
    }

    // space: stars + a ringed planet
    Item {
        anchors.fill: parent
        visible: backdrop.decor === "stars"
        Repeater {
            model: 70
            Rectangle {
                property real s: index % 5 === 0 ? 4 : 3
                width: s; height: s; radius: s / 2
                x: backdrop.rnd(index, 1) * backdrop.width
                y: backdrop.rnd(index, 2) * backdrop.height
                color: index % 3 === 0 ? backdrop.accent : "#FFFFFF"
                opacity: 0.25 + backdrop.rnd(index, 5) * 0.5
            }
        }
        Rectangle { x: 610; y: 300; width: 150; height: 150; radius: 75; color: backdrop.accent2; opacity: 0.16 }
        Rectangle { x: 585; y: 358; width: 200; height: 34; radius: 17; color: "transparent"; border.width: 2; border.color: backdrop.accent; opacity: 0.22; rotation: -18 }
    }

    // magic: golden four-point sparkles + a crescent-ish moon
    Item {
        anchors.fill: parent
        visible: backdrop.decor === "sparkles"
        Rectangle { x: 620; y: 40; width: 110; height: 110; radius: 55; color: "transparent"; border.width: 3; border.color: backdrop.accent; opacity: 0.16 }
        Rectangle { x: 648; y: 34; width: 100; height: 100; radius: 50; color: Qt.rgba(0.055, 0.063, 0.188, 1); opacity: 0.9 }
        Repeater {
            model: 16
            Item {
                property real s: 10 + backdrop.rnd(index, 3) * 16
                x: backdrop.rnd(index, 1) * (backdrop.width - 30)
                y: backdrop.rnd(index, 2) * (backdrop.height - 30)
                width: s; height: s
                opacity: 0.35
                Rectangle { anchors.centerIn: parent; width: parent.s; height: 2; color: backdrop.accent }
                Rectangle { anchors.centerIn: parent; width: 2; height: parent.s; color: backdrop.accent }
                Rectangle { anchors.centerIn: parent; width: parent.s * 0.55; height: 1; color: backdrop.accent2; rotation: 45 }
                Rectangle { anchors.centerIn: parent; width: parent.s * 0.55; height: 1; color: backdrop.accent2; rotation: -45 }
            }
        }
    }

    // dino: jungle leaves in the corners
    Item {
        anchors.fill: parent
        visible: backdrop.decor === "leaves"
        Repeater {
            model: 10
            Rectangle {
                property bool onLeft: index < 5
                property int k: index % 5
                width: 150 - k * 12; height: 34 - k * 2; radius: height / 2
                x: onLeft ? -60 + k * 6 : backdrop.width - 90 - k * 6
                y: onLeft ? backdrop.height - 30 - k * 46 : 6 + k * 40
                rotation: onLeft ? -35 - k * 12 : 145 + k * 12
                color: k % 2 === 0 ? "#4C7A32" : "#5E8C3A"
                opacity: 0.32
            }
        }
        Rectangle { anchors.left: parent.left; anchors.right: parent.right; anchors.bottom: parent.bottom; height: 8; color: backdrop.accent2; opacity: 0.25 }
    }

    // neon-arcade: horizon grid
    Item {
        anchors.fill: parent
        visible: backdrop.decor === "neongrid"
        Repeater {
            model: 9
            Rectangle {
                x: 0; width: backdrop.width; height: 1
                y: 250 + Math.pow(index + 1, 1.7) * 6
                color: backdrop.line; opacity: 0.35
            }
        }
        Repeater {
            model: 21
            Rectangle {
                width: 1; height: 240
                x: 400 + (index - 10) * 44; y: 250 + 0
                transformOrigin: Item.Top
                rotation: (index - 10) * -2.6
                color: backdrop.line; opacity: 0.3
            }
        }
        Rectangle { x: 0; y: 248; width: backdrop.width; height: 2; color: backdrop.accent; opacity: 0.6 }
        Rectangle { x: 0; y: 244; width: backdrop.width; height: 1; color: backdrop.accent2; opacity: 0.35 }
    }

    // dreamy-pastel: soft clouds + little diamonds
    Item {
        anchors.fill: parent
        visible: backdrop.decor === "clouds"
        Repeater {
            model: [[60, 70, 1.0], [560, 280, 1.3], [300, 390, 0.8], [690, 60, 0.7]]
            Item {
                x: modelData[0]; y: modelData[1]; opacity: 0.85
                property real k: modelData[2]
                Rectangle { x: 0; y: 22 * k; width: 90 * k; height: 30 * k; radius: 15 * k; color: "#FFFFFF" }
                Rectangle { x: 16 * k; y: 6 * k; width: 40 * k; height: 40 * k; radius: 20 * k; color: "#FFFFFF" }
                Rectangle { x: 44 * k; y: 0; width: 34 * k; height: 34 * k; radius: 17 * k; color: "#FFFFFF" }
            }
        }
        Repeater {
            model: 14
            Rectangle {
                width: 8; height: 8; rotation: 45
                x: backdrop.rnd(index, 1) * (backdrop.width - 12)
                y: backdrop.rnd(index, 2) * (backdrop.height - 12)
                color: index % 3 === 0 ? backdrop.accent : (index % 3 === 1 ? backdrop.accent2 : "#B9D8FF")
                opacity: 0.55
            }
        }
    }

    // kawaii-pop: polka dots + sticker blobs
    Item {
        anchors.fill: parent
        visible: backdrop.decor === "stickers"
        Repeater {
            model: 40
            Rectangle {
                width: 14; height: 14; radius: 7
                x: (index % 10) * 84 + (Math.floor(index / 10) % 2) * 42 + 10
                y: Math.floor(index / 10) * 120 + 20
                color: backdrop.accent; opacity: 0.16
            }
        }
        Repeater {
            model: 9
            Rectangle {
                property real s: 22 + backdrop.rnd(index, 3) * 20
                width: s; height: s; radius: index % 2 === 0 ? s / 2 : 6
                rotation: backdrop.rnd(index, 4) * 40
                x: backdrop.rnd(index, 1) * (backdrop.width - 40)
                y: backdrop.rnd(index, 2) * (backdrop.height - 40)
                color: "transparent"; border.width: 3
                border.color: index % 3 === 0 ? backdrop.focusTint : (index % 3 === 1 ? backdrop.accent2 : backdrop.accent)
                opacity: 0.4
            }
        }
    }

    // fairy-garden: fireflies with soft halo
    Item {
        anchors.fill: parent
        visible: backdrop.decor === "fireflies"
        Repeater {
            model: 24
            Item {
                x: backdrop.rnd(index, 1) * (backdrop.width - 20)
                y: backdrop.rnd(index, 2) * (backdrop.height - 20)
                Rectangle { anchors.centerIn: parent; width: 18; height: 18; radius: 9; color: backdrop.focusTint; opacity: 0.10 }
                Rectangle { anchors.centerIn: parent; width: 5; height: 5; radius: 2.5; color: backdrop.focusTint; opacity: 0.7 }
            }
        }
        Repeater {
            model: 7
            Rectangle {
                width: 46; height: 22; radius: 11
                x: 20 + index * 118; y: backdrop.height - 16 - (index % 2) * 10
                rotation: index % 2 === 0 ? -20 : 20
                color: backdrop.accent; opacity: 0.22
            }
        }
    }

    // moonwalk: spotlight cones + dancefloor checkerboard
    Item {
        anchors.fill: parent
        visible: backdrop.decor === "stage"
        Repeater {
            model: [[-30, 14], [330, -4], [690, -14]]
            Rectangle {
                x: modelData[0]; y: -20; width: 150; height: 560
                transformOrigin: Item.Top
                rotation: modelData[1]
                gradient: Gradient {
                    GradientStop { position: 0.0; color: "#26FFFFFF" }
                    GradientStop { position: 1.0; color: "#00FFFFFF" }
                }
            }
        }
        Repeater {
            model: 68
            Rectangle {
                width: 20; height: 12
                x: (index % 34) * 24; y: backdrop.height - 24 + Math.floor(index / 34) * 12
                color: ((index % 34) + Math.floor(index / 34)) % 2 === 0 ? "#E8EAF0" : "#15151A"
                opacity: 0.16
            }
        }
        Rectangle { x: 0; y: backdrop.height - 26; width: backdrop.width; height: 2; color: backdrop.accent2; opacity: 0.8 }
    }

    // web-hero: radial web in two corners + diagonal speed lines
    Item {
        anchors.fill: parent
        visible: backdrop.decor === "web"
        Repeater {
            model: 8
            Rectangle {
                width: 2; height: 900; x: 40 + index * 120; y: -200
                rotation: 28
                color: "#FFFFFF"; opacity: 0.05
            }
        }
        Repeater {
            model: 2
            Item {
                x: index === 0 ? backdrop.width : 0; y: index === 0 ? backdrop.height : 0
                Repeater {
                    model: 6
                    Rectangle {
                        width: 420; height: 1; color: "#FFFFFF"; opacity: 0.16
                        transformOrigin: Item.Left
                        rotation: (index === 0 ? 180 : 0) + 4 + modelData * 15 + (index === 0 ? 0 : 0)
                    }
                }
                Repeater {
                    model: 4
                    Rectangle {
                        width: 120 * (modelData + 1); height: width; radius: width / 2
                        x: -width / 2; y: -height / 2
                        color: "transparent"; border.width: 1; border.color: "#FFFFFF"; opacity: 0.10
                    }
                }
            }
        }
    }

    // pulse: restrained premium-tech ambience. Static only: no shader,
    // blur or animation, so it stays cheap even on the smaller Pi targets.
    Item {
        anchors.fill: parent
        visible: backdrop.decor === "pulse"

        Rectangle {
            x: 555; y: -130; width: 360; height: 360; radius: 180
            color: backdrop.accent2; opacity: 0.055
        }
        Rectangle {
            x: -135; y: 300; width: 330; height: 330; radius: 165
            color: backdrop.accent; opacity: 0.045
        }
        Repeater {
            model: 6
            Rectangle {
                x: 510 + index * 43
                y: 82 + index * 12
                width: 30; height: 3; radius: 1.5
                color: index % 2 === 0 ? backdrop.accent : backdrop.accent2
                opacity: 0.18 + index * 0.025
            }
        }
        Repeater {
            model: 5
            Rectangle {
                x: 86 + index * 148
                y: 414
                width: 92; height: 1
                color: index % 2 === 0 ? backdrop.accent : backdrop.accent2
                opacity: 0.14
            }
        }
        Rectangle {
            x: 600; y: 176; width: 250; height: 1
            rotation: -28
            color: backdrop.line; opacity: 0.18
        }
        Rectangle {
            x: 628; y: 207; width: 210; height: 1
            rotation: -28
            color: backdrop.accent; opacity: 0.10
        }
    }

    // night-guardian: skyline silhouette + signal ring + gold edge
    Item {
        anchors.fill: parent
        visible: backdrop.decor === "skyline"
        Rectangle { x: 640; y: 26; width: 120; height: 120; radius: 60; color: "transparent"; border.width: 2; border.color: backdrop.accent; opacity: 0.16 }
        Rectangle { x: 662; y: 48; width: 76; height: 76; radius: 38; color: "transparent"; border.width: 1; border.color: backdrop.accent; opacity: 0.14 }
        Repeater {
            model: 25
            Rectangle {
                property real h: 26 + backdrop.rnd(index, 1) * 70
                width: 30; height: h
                x: index * 32; y: backdrop.height - h
                color: "#171B22"
                Rectangle { x: 6; y: 8; width: 3; height: 3; color: backdrop.accent; opacity: index % 4 === 0 ? 0.7 : 0 }
                Rectangle { x: 18; y: 20; width: 3; height: 3; color: backdrop.accent; opacity: index % 5 === 0 ? 0.6 : 0 }
            }
        }
        Rectangle { anchors.left: parent.left; anchors.right: parent.right; anchors.bottom: parent.bottom; height: 3; color: backdrop.accent }
    }

    // ocean: rising bubbles + a soft coral glow at the sea floor
    Item {
        anchors.fill: parent
        visible: backdrop.decor === "bubbles"
        Rectangle {
            anchors.left: parent.left; anchors.right: parent.right; anchors.bottom: parent.bottom
            height: 70; color: backdrop.accent2; opacity: 0.06
        }
        Repeater {
            model: 26
            Rectangle {
                property real s: 6 + backdrop.rnd(index, 3) * 22
                width: s; height: s; radius: s / 2
                x: 470 + backdrop.rnd(index, 1) * 320
                y: backdrop.rnd(index, 2) * (backdrop.height - s)
                color: "transparent"
                border.width: s > 18 ? 2 : 1
                border.color: index % 4 === 0 ? backdrop.accent2 : backdrop.accent
                opacity: 0.16 + backdrop.rnd(index, 5) * 0.18
            }
        }
        Repeater {
            model: 9
            Rectangle {
                width: 14 + index * 3; height: 30 + backdrop.rnd(index, 7) * 40
                x: 20 + index * 46; y: backdrop.height - height
                radius: width / 2; color: backdrop.accent2; opacity: 0.10
            }
        }
    }

    // vinyl: a record with grooves and label, plus a thin dial line
    Item {
        anchors.fill: parent
        visible: backdrop.decor === "vinyl"
        Rectangle { x: 560; y: 250; width: 300; height: 300; radius: 150; color: "#000000"; opacity: 0.32 }
        Repeater {
            model: 6
            Rectangle {
                property real d: 280 - index * 34
                x: 710 - d / 2; y: 400 - d / 2; width: d; height: d; radius: d / 2
                color: "transparent"; border.width: 1; border.color: backdrop.accent; opacity: 0.12
            }
        }
        Rectangle { x: 670; y: 360; width: 80; height: 80; radius: 40; color: backdrop.accent2; opacity: 0.28 }
        Rectangle { x: 704; y: 394; width: 12; height: 12; radius: 6; color: "#000000"; opacity: 0.6 }
        Rectangle { x: 24; y: backdrop.height - 30; width: 360; height: 2; color: backdrop.accent; opacity: 0.22 }
        Repeater {
            model: 13
            Rectangle { x: 24 + index * 30; y: backdrop.height - (index % 2 === 0 ? 40 : 36); width: 2; height: index % 2 === 0 ? 12 : 8; color: backdrop.accent; opacity: 0.22 }
        }
    }

    // rainbow: concentric arcs rising from the bottom-right corner
    Item {
        anchors.fill: parent
        visible: backdrop.decor === "rainbow"
        clip: true
        Repeater {
            model: ["#C2255C", "#F08C00", "#F4B860", "#2B8A3E", "#1C6FC4", "#5B36C9"]
            Rectangle {
                property real d: 520 - index * 44
                x: backdrop.width - d / 2 - 10; y: backdrop.height - d / 2 + 20
                width: d; height: d; radius: d / 2
                color: "transparent"; border.width: 16; border.color: modelData; opacity: 0.16
            }
        }
        Repeater {
            model: 3
            Rectangle {
                // Low on the screen: the status icons stand on the plain background.
                x: 40 + index * 170; y: 392 + (index % 2) * 34
                width: 90; height: 30; radius: 15; color: "#FFFFFF"; opacity: 0.9
                Rectangle { x: 18; y: -14; width: 40; height: 40; radius: 20; color: "#FFFFFF" }
            }
        }
    }
}