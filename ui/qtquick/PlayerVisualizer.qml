import QtQuick

// Phase 14 §23.0a — lightweight, provider-neutral Player visualization.
// This component is deliberately self-contained so the large Player shell
// stays readable and the animation can be profiled/replaced independently.
Item {
    id: visualizer

    property string visualStyle: "off"
    property string intensity: "normal"
    property bool playing: false
    // A provider may apply volume=0 before its PCM reaches PipeWire. In that
    // case the bus analyzer correctly sees digital silence even though the
    // track is still playing. Keep the visualizer alive with its deterministic
    // fallback while muted; as soon as volume is >0, real analysis wins again.
    property bool muted: false
    property bool retroTheme: false
    property color primaryColor: "#F59ACA"
    property color secondaryColor: "#FFB8D8"
    property color edgeColor: "#F59ACA"
    property var analysis: ({"available": false, "rms": 0, "peak": 0, "transient": 0, "bands": [], "waveform": []})

    property real phase: 0
    property var retroPeaks: []
    property var retroPeakHolds: []

    clip: true
    opacity: playing ? 0.95 : 0.32

    function energy() {
        if (intensity === "calm") return 0.68
        if (intensity === "lively") return 1.28
        return 1.0
    }

    function analysisAvailable() {
        return analysis && analysis.available === true
               && analysis.bands && analysis.bands.length > 0
    }

    // Cheap perceptual transfer curve: preserve the real FFT shape while
    // making quieter bands readable on a small display. This is display-only;
    // it does not amplify audio or add fake frequency energy.
    function visualLevel(value) {
        var v = Math.max(0, Math.min(1, Number(value || 0)))
        if (v <= 0) return 0
        var exponent = intensity === "lively" ? 0.54 : (intensity === "calm" ? 0.72 : 0.62)
        var gain = intensity === "lively" ? 1.04 : (intensity === "calm" ? 0.92 : 1.0)
        return Math.min(0.98, Math.pow(v, exponent) * gain)
    }

    function bandValue(index, count) {
        var bands = analysis && analysis.bands ? analysis.bands : []
        if (analysisAvailable()) {
            if (bands.length === 1) return visualLevel(bands[0])
            var pos = count <= 1 ? 0 : index * (bands.length - 1) / (count - 1)
            var lo = Math.floor(pos)
            var hi = Math.min(bands.length - 1, lo + 1)
            var mix = pos - lo
            var raw = Number(bands[lo] || 0) * (1 - mix) + Number(bands[hi] || 0) * mix
            return visualLevel(raw)
        }
        // No fabricated spectrum: without real PCM, frequency views stay flat.
        return 0
    }

    function bandAverage(fromIndex, toIndex) {
        var bands = analysis && analysis.bands ? analysis.bands : []
        if (!analysisAvailable()) return 0
        var sum = 0
        var count = 0
        var end = Math.min(toIndex, bands.length - 1)
        for (var i = Math.max(0, fromIndex); i <= end; ++i) {
            sum += visualLevel(bands[i])
            count += 1
        }
        return count > 0 ? sum / count : 0
    }

    function levelRMS() {
        return analysisAvailable() ? visualLevel(analysis.rms) : 0
    }

    function levelPeak() {
        return analysisAvailable() ? visualLevel(analysis.peak) : 0
    }

    function levelTransient() {
        return analysisAvailable() ? visualLevel(analysis.transient) : 0
    }

    function retroLevel(index) {
        return bandValue(index, 14)
    }

    function updateRetroPeaks() {
        var count = 14
        var holdFrames = intensity === "lively" ? 3 : (intensity === "calm" ? 8 : 5)
        var decay = intensity === "lively" ? 0.045 : (intensity === "calm" ? 0.022 : 0.032)
        for (var i = 0; i < count; ++i) {
            var level = Math.min(1, retroLevel(i))
            var peak = retroPeaks[i] === undefined ? level : retroPeaks[i]
            var hold = retroPeakHolds[i] === undefined ? 0 : retroPeakHolds[i]
            if (level >= peak) {
                peak = level
                hold = holdFrames
            } else if (hold > 0) {
                hold -= 1
            } else {
                peak = Math.max(level, peak - decay)
            }
            retroPeaks[i] = peak
            retroPeakHolds[i] = hold
        }
    }

    Behavior on opacity { NumberAnimation { duration: 180 } }

    function needsPhaseAnimation() {
        return visualStyle === "dots" || visualStyle === "pulse"
               || visualStyle === "fog" || visualStyle === "fireflies"
               || visualStyle === "aurora" || visualStyle === "particle-orb"
    }

    Timer {
        id: phaseTimer
        interval: visualizer.intensity === "lively" ? 80
                  : (visualizer.intensity === "calm" ? 140 : 100)
        running: visualizer.visible && visualizer.playing && visualizer.needsPhaseAnimation()
        repeat: true
        onTriggered: {
            visualizer.phase = (visualizer.phase + 0.16 * visualizer.energy()) % 1000
            canvas.requestPaint()
        }
    }

    Canvas {
        id: canvas
        objectName: "visualizer-canvas"
        anchors.fill: parent
        antialiasing: !visualizer.retroTheme

        onWidthChanged: requestPaint()
        onHeightChanged: requestPaint()

        Connections {
            target: visualizer
            function onVisualStyleChanged() { canvas.requestPaint() }
            function onIntensityChanged() { canvas.requestPaint() }
            function onPlayingChanged() { canvas.requestPaint() }
            function onMutedChanged() { canvas.requestPaint() }
            function onPrimaryColorChanged() { canvas.requestPaint() }
            function onSecondaryColorChanged() { canvas.requestPaint() }
            function onEdgeColorChanged() { canvas.requestPaint() }
            function onAnalysisChanged() {
                // Hidden visualizers must not decode and repaint at 10 Hz.
                if (!visualizer.visible) return
                if (visualizer.visualStyle === "retro-peak") visualizer.updateRetroPeaks()
                // The next step of a moving style draws the new levels. Two
                // paints per step would double the load for the same picture.
                if (!phaseTimer.running) canvas.requestPaint()
            }
        }

        onPaint: {
            var ctx = getContext("2d")
            ctx.reset()
            ctx.clearRect(0, 0, width, height)
            if (width <= 0 || height <= 0 || visualizer.visualStyle === "off") return

            var w = width
            var h = height
            var phase = visualizer.phase
            var energy = visualizer.energy()
            var motion = visualizer.playing ? energy : 0.18
            var centerY = h * 0.5
            var visualStyle = visualizer.visualStyle
            var primaryColor = visualizer.primaryColor
            var secondaryColor = visualizer.secondaryColor
            var edgeColor = visualizer.edgeColor
            ctx.lineCap = visualizer.retroTheme ? "butt" : "round"

            if (visualStyle === "bars") {
                var count = visualizer.retroTheme ? 14 : 18
                var gap = visualizer.retroTheme ? 4 : 3
                var barW = Math.max(2, (w - gap * (count - 1)) / count)
                for (var i = 0; i < count; ++i) {
                    var raw = visualizer.bandValue(i, count)
                    var barH = Math.max(3, h * (0.08 + 0.86 * raw * motion))
                    ctx.globalAlpha = visualizer.playing ? (0.64 + 0.26 * raw) : 0.34
                    ctx.fillStyle = (i % 4 === 0) ? secondaryColor : primaryColor
                    ctx.fillRect(i * (barW + gap), h - barH, barW, barH)
                }
                ctx.globalAlpha = 1
                return
            }

            if (visualStyle === "retro-peak") {
                var retroCount = 14
                var retroGap = 4
                var retroBarW = Math.max(3, (w - retroGap * (retroCount - 1)) / retroCount)
                for (var rp = 0; rp < retroCount; ++rp) {
                    var level = Math.min(1, visualizer.retroLevel(rp))
                    if (!visualizer.playing) level *= 0.30
                    var levelH = Math.max(4, h * level)
                    var blocks = Math.max(1, Math.floor(levelH / 6))
                    var blockH = Math.max(2, Math.min(4, h / 18))
                    var x0 = rp * (retroBarW + retroGap)
                    for (var rb = 0; rb < blocks; ++rb) {
                        ctx.globalAlpha = visualizer.playing ? 0.78 + 0.18 * (rb / blocks) : 0.28
                        ctx.fillStyle = rb > blocks * 0.72 ? secondaryColor : primaryColor
                        ctx.fillRect(x0, h - (rb + 1) * 6, retroBarW, blockH)
                    }
                    var peak = visualizer.retroPeaks[rp]
                    if (peak === undefined) peak = level
                    var peakY = Math.max(1, h - h * Math.min(1, peak))
                    ctx.fillStyle = secondaryColor
                    ctx.globalAlpha = visualizer.playing ? 0.95 : 0.34
                    var dashW = Math.max(2, retroBarW / 3)
                    ctx.fillRect(x0, peakY, dashW, 2)
                    ctx.fillRect(x0 + retroBarW - dashW, peakY, dashW, 2)
                }
                ctx.globalAlpha = 1
                return
            }

            if (visualStyle === "wave") {
                var waveform = visualizer.analysis && visualizer.analysis.waveform ? visualizer.analysis.waveform : []
                ctx.beginPath()
                ctx.strokeStyle = primaryColor
                ctx.globalAlpha = visualizer.playing ? 0.94 : 0.28
                ctx.lineWidth = Math.max(1.2, h * 0.035)
                if (visualizer.analysisAvailable() && waveform.length > 1) {
                    for (var wi = 0; wi < waveform.length; ++wi) {
                        var wx = wi * w / (waveform.length - 1)
                        var sample = Number(waveform[wi] || 0)
                        var wy = centerY + sample * h * 0.40
                        if (wi === 0) ctx.moveTo(wx, wy)
                        else ctx.lineTo(wx, wy)
                    }
                } else {
                    ctx.moveTo(0, centerY)
                    ctx.lineTo(w, centerY)
                }
                ctx.stroke()
                ctx.globalAlpha = 1
                return
            }

            if (visualStyle === "mirror-spectrum") {
                // Thin mirrored spectrum lines, matching the uploaded/reference
                // style: every line is driven by a real logarithmic frequency
                // band and extends equally above/below the center axis.
                var lineCount = Math.max(24, Math.min(56, Math.floor(w / 7)))
                var lineStep = w / lineCount
                ctx.beginPath()
                ctx.strokeStyle = edgeColor
                ctx.lineWidth = 1
                ctx.globalAlpha = 0.65
                ctx.moveTo(0, centerY)
                ctx.lineTo(w, centerY)
                ctx.stroke()

                for (var ls = 0; ls < lineCount; ++ls) {
                    var spectrumLevel = visualizer.bandValue(ls, lineCount)
                    var half = Math.max(1, spectrumLevel * h * 0.49)
                    var lx = lineStep * (ls + 0.5)
                    ctx.beginPath()
                    ctx.moveTo(lx, centerY - half)
                    ctx.lineTo(lx, centerY + half)
                    ctx.strokeStyle = spectrumLevel > 0.72 ? secondaryColor
                                    : (spectrumLevel > 0.38 ? primaryColor : edgeColor)
                    ctx.lineWidth = spectrumLevel > 0.68 ? 1.5 : 1
                    ctx.globalAlpha = visualizer.playing ? (0.50 + 0.48 * spectrumLevel) : 0.24
                    ctx.stroke()
                }
                ctx.globalAlpha = 1
                return
            }

            if (visualStyle === "dots") {
                var dots = 19
                var step = w / dots
                for (var d = 0; d < dots; ++d) {
                    var dotLevel = visualizer.bandValue(d, dots)
                    var drift = Math.sin(phase * 0.85 + d * 0.31)
                    var dy = centerY + (0.5 - dotLevel) * h * 0.55 + drift * h * 0.07 * motion
                    var radius = Math.max(1.8, h * (0.028 + 0.035 * dotLevel * motion))
                    ctx.beginPath()
                    ctx.arc(step * (d + 0.5), dy, radius, 0, Math.PI * 2)
                    ctx.fillStyle = d % 3 === 0 ? secondaryColor : primaryColor
                    ctx.globalAlpha = visualizer.playing ? 0.82 : 0.30
                    ctx.fill()
                }
                ctx.globalAlpha = 1
                return
            }

            if (visualStyle === "fog") {
                // Long, layered mist trails instead of separate translucent
                // circles. This reads as actual fog in the narrow Player strip
                // and stays cheap enough for Pi 3 class hardware.
                var fogEnergy = [
                    visualizer.bandAverage(0, 4),
                    visualizer.bandAverage(5, 10),
                    visualizer.bandAverage(11, 15)
                ]
                var fogColors = [edgeColor, primaryColor, secondaryColor]
                var fogRMS = visualizer.levelRMS()
                for (var f = 0; f < 5; ++f) {
                    var tone = fogEnergy[f % 3]
                    var baseY = h * (0.24 + f * 0.13)
                    var amp = h * (0.045 + 0.09 * tone) * motion
                    var speed = 0.22 + f * 0.035
                    var thickness = h * (0.24 + 0.11 * tone + 0.025 * (f % 2))

                    ctx.beginPath()
                    for (var fx = -18; fx <= w + 18; fx += 10) {
                        var fy = baseY
                                 + Math.sin(fx * (0.016 + f * 0.0018) + phase * speed + f * 1.37) * amp
                                 + Math.cos(fx * 0.006 - phase * 0.13 + f * 0.91) * amp * 0.55
                        if (fx === -18) ctx.moveTo(fx, fy)
                        else ctx.lineTo(fx, fy)
                    }
                    ctx.strokeStyle = fogColors[f % 3]
                    ctx.lineWidth = Math.max(5, thickness)
                    ctx.globalAlpha = visualizer.playing ? (0.035 + 0.07 * tone + 0.018 * fogRMS) : 0.024
                    ctx.stroke()

                    ctx.beginPath()
                    for (var fx2 = -18; fx2 <= w + 18; fx2 += 10) {
                        var fy2 = baseY
                                  + Math.sin(fx2 * (0.016 + f * 0.0018) + phase * speed + f * 1.37) * amp
                                  + Math.cos(fx2 * 0.006 - phase * 0.13 + f * 0.91) * amp * 0.55
                        if (fx2 === -18) ctx.moveTo(fx2, fy2)
                        else ctx.lineTo(fx2, fy2)
                    }
                    ctx.strokeStyle = (f % 2 === 0) ? primaryColor : secondaryColor
                    ctx.lineWidth = Math.max(2, thickness * 0.36)
                    ctx.globalAlpha = visualizer.playing ? (0.035 + 0.08 * tone) : 0.018
                    ctx.stroke()
                }

                ctx.beginPath()
                var floorY = h * (0.77 + Math.sin(phase * 0.18) * 0.035)
                for (var fogX = -12; fogX <= w + 12; fogX += 12) {
                    var floorWave = floorY + Math.sin(fogX * 0.013 - phase * 0.27) * h * 0.045
                    if (fogX === -12) ctx.moveTo(fogX, floorWave)
                    else ctx.lineTo(fogX, floorWave)
                }
                ctx.strokeStyle = edgeColor
                ctx.lineWidth = Math.max(7, h * (0.26 + 0.08 * fogRMS))
                ctx.globalAlpha = visualizer.playing ? 0.035 + 0.035 * fogRMS : 0.018
                ctx.stroke()
                ctx.globalAlpha = 1
                return
            }

            if (visualStyle === "fireflies") {
                var flyTransient = visualizer.levelTransient()
                for (var fl = 0; fl < 18; ++fl) {
                    var bx = ((fl * 37) % 101) / 100
                    var by = ((fl * 61 + 17) % 97) / 96
                    var flyBand = visualizer.bandValue(fl, 18)
                    var flyX = w * bx + Math.sin(phase * (0.62 + (fl % 5) * 0.05) + fl) * (5 + 8 * flyBand) * motion
                    var flyY = h * (0.12 + by * 0.76) + Math.cos(phase * (0.48 + (fl % 4) * 0.06) + fl * 1.3) * (4 + 8 * flyBand) * motion
                    var blink = Math.max(flyBand, 0.18 + 0.82 * flyTransient)
                    var flyR = Math.max(1.3, h * (0.018 + 0.026 * blink))
                    ctx.beginPath()
                    ctx.arc(flyX, flyY, flyR * 2.7, 0, Math.PI * 2)
                    ctx.fillStyle = fl % 3 === 0 ? secondaryColor : primaryColor
                    ctx.globalAlpha = visualizer.playing ? 0.035 + 0.11 * blink : 0.018
                    ctx.fill()
                    ctx.beginPath()
                    ctx.arc(flyX, flyY, flyR, 0, Math.PI * 2)
                    ctx.globalAlpha = visualizer.playing ? 0.34 + 0.62 * blink : 0.16
                    ctx.fill()
                }
                ctx.globalAlpha = 1
                return
            }

            if (visualStyle === "aurora") {
                // Luminous moving ribbons: broad glow + colored body + a thin
                // bright filament. The three audio ranges move differently,
                // which gives depth instead of three flat filled stripes.
                var auroraColors = [primaryColor, secondaryColor, edgeColor]
                var auroraEnergy = [
                    visualizer.bandAverage(0, 4),
                    visualizer.bandAverage(5, 10),
                    visualizer.bandAverage(11, 15)
                ]
                for (var band = 0; band < 3; ++band) {
                    var bandEnergy = auroraEnergy[band]
                    var base = h * (0.27 + band * 0.21)
                    var ampA = h * (0.065 + 0.14 * bandEnergy) * motion
                    var speedA = 0.44 + band * 0.11
                    var colorA = auroraColors[band]

                    // Outer glow.
                    ctx.beginPath()
                    for (var ax = -12; ax <= w + 12; ax += 7) {
                        var ay = base
                                 + Math.sin(ax * (0.020 + band * 0.0035) + phase * speedA + band * 1.5) * ampA
                                 + Math.sin(ax * 0.007 - phase * (0.21 + band * 0.025) + band) * ampA * 0.72
                        if (ax === -12) ctx.moveTo(ax, ay)
                        else ctx.lineTo(ax, ay)
                    }
                    ctx.strokeStyle = colorA
                    ctx.lineWidth = Math.max(7, h * (0.20 + 0.08 * bandEnergy))
                    ctx.globalAlpha = visualizer.playing ? (0.045 + 0.085 * bandEnergy) : 0.025
                    ctx.stroke()

                    // Colored body.
                    ctx.beginPath()
                    for (var bx = -12; bx <= w + 12; bx += 7) {
                        var by = base
                                 + Math.sin(bx * (0.020 + band * 0.0035) + phase * speedA + band * 1.5) * ampA
                                 + Math.sin(bx * 0.007 - phase * (0.21 + band * 0.025) + band) * ampA * 0.72
                        if (bx === -12) ctx.moveTo(bx, by)
                        else ctx.lineTo(bx, by)
                    }
                    ctx.strokeStyle = colorA
                    ctx.lineWidth = Math.max(3, h * (0.085 + 0.045 * bandEnergy))
                    ctx.globalAlpha = visualizer.playing ? (0.11 + 0.22 * bandEnergy) : 0.05
                    ctx.stroke()

                    // Bright glassy filament.
                    ctx.beginPath()
                    for (var lx = -12; lx <= w + 12; lx += 7) {
                        var ly = base
                                 + Math.sin(lx * (0.020 + band * 0.0035) + phase * speedA + band * 1.5) * ampA
                                 + Math.sin(lx * 0.007 - phase * (0.21 + band * 0.025) + band) * ampA * 0.72
                        if (lx === -12) ctx.moveTo(lx, ly)
                        else ctx.lineTo(lx, ly)
                    }
                    ctx.strokeStyle = (band === 1) ? primaryColor : secondaryColor
                    ctx.lineWidth = Math.max(1.2, h * (0.018 + 0.012 * bandEnergy))
                    ctx.globalAlpha = visualizer.playing ? (0.30 + 0.48 * bandEnergy) : 0.12
                    ctx.stroke()
                }

                // Very faint counter-moving curtain for parallax/depth.
                var auroraRMS = visualizer.levelRMS()
                ctx.beginPath()
                for (var cx = -10; cx <= w + 10; cx += 8) {
                    var cy = h * 0.50
                             + Math.sin(cx * 0.015 - phase * 0.31) * h * (0.06 + 0.08 * auroraRMS)
                             + Math.cos(cx * 0.005 + phase * 0.17) * h * 0.045
                    if (cx === -10) ctx.moveTo(cx, cy)
                    else ctx.lineTo(cx, cy)
                }
                ctx.strokeStyle = edgeColor
                ctx.lineWidth = Math.max(5, h * 0.13)
                ctx.globalAlpha = visualizer.playing ? 0.035 + 0.055 * auroraRMS : 0.02
                ctx.stroke()
                ctx.globalAlpha = 1
                return
            }

            if (visualStyle === "particle-orb") {
                var orbX = w * 0.5
                var orbY = centerY
                var orbRMS = visualizer.levelRMS()
                var orbTransient = visualizer.levelTransient()
                var baseR = Math.max(10, Math.min(h * (0.25 + 0.08 * orbRMS), w * 0.12))
                var particleCount = 52
                for (var op = 0; op < particleCount; ++op) {
                    var a = (Math.PI * 2 * op / particleCount) - Math.PI / 2
                    var response = visualizer.bandValue(op, particleCount)
                    var radial = baseR + h * (0.02 + response * 0.21 * motion)
                    var ox = orbX + Math.cos(a) * radial
                    var oy = orbY + Math.sin(a) * radial
                    var pr = Math.max(1.0, h * (0.010 + response * 0.021 + orbTransient * 0.008))
                    ctx.beginPath()
                    ctx.arc(ox, oy, pr, 0, Math.PI * 2)
                    ctx.fillStyle = op % 4 === 0 ? secondaryColor : primaryColor
                    ctx.globalAlpha = visualizer.playing ? (0.32 + 0.64 * response) : 0.18
                    ctx.fill()
                }
                for (var ip = 0; ip < 26; ++ip) {
                    var ia = Math.PI * 2 * ip / 26 + phase * (0.035 + 0.06 * orbRMS)
                    var ir = baseR * (0.56 + 0.10 * orbRMS + 0.04 * Math.sin(phase + ip * 0.7))
                    ctx.beginPath()
                    ctx.arc(orbX + Math.cos(ia) * ir, orbY + Math.sin(ia) * ir,
                            Math.max(0.9, h * (0.009 + 0.009 * orbRMS)), 0, Math.PI * 2)
                    ctx.fillStyle = edgeColor
                    ctx.globalAlpha = visualizer.playing ? (0.18 + 0.42 * orbRMS) : 0.12
                    ctx.fill()
                }
                ctx.globalAlpha = 1
                return
            }

            // "pulse": calm ambient rings driven by true bus RMS/peak when
            // available; the existing phase only provides smooth outward motion.
            var pulseRMS = visualizer.levelRMS()
            var pulsePeak = visualizer.levelPeak()
            var pulseTransient = visualizer.levelTransient()
            var maxR = Math.max(h * 0.48, h * (0.52 + 0.34 * pulsePeak))
            for (var ring = 0; ring < 4; ++ring) {
                var cycle = (phase * (0.24 + 0.35 * pulseRMS) + ring / 4) % 1
                var r = h * (0.08 + 0.07 * pulseTransient) + maxR * cycle
                ctx.beginPath()
                ctx.arc(w * 0.5, centerY, r, 0, Math.PI * 2)
                ctx.strokeStyle = ring % 2 === 0 ? primaryColor : edgeColor
                ctx.lineWidth = Math.max(1.2, h * (0.018 + 0.022 * pulsePeak))
                ctx.globalAlpha = visualizer.playing ? ((0.16 + 0.48 * pulseRMS) * (1 - cycle)) : 0.10
                ctx.stroke()
            }
            ctx.beginPath()
            ctx.arc(w * 0.5, centerY, Math.max(2.5, h * (0.04 + 0.07 * pulseRMS + 0.04 * pulseTransient)), 0, Math.PI * 2)
            ctx.fillStyle = secondaryColor
            ctx.globalAlpha = visualizer.playing ? (0.35 + 0.58 * pulsePeak) : 0.22
            ctx.fill()
            ctx.globalAlpha = 1
        }
    }
}