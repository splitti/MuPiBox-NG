.pragma library

// Cover Flow follows the real scroll position, not the integer currentIndex.
// The old index-based 0/±60 degree step caused adjacent covers to wait until
// the selection changed before rotating (visible as a late flip while swiping).
function distance(cardX, cardWidth, contentX, viewportWidth, spacing) {
    var stride = cardWidth + spacing
    if (!isFinite(stride) || stride <= 0 || !isFinite(cardX) ||
            !isFinite(contentX) || !isFinite(viewportWidth)) return 0
    return (cardX + cardWidth / 2 - (contentX + viewportWidth / 2)) / stride
}

function boundedDistance(distanceFromCenter) {
    if (!isFinite(distanceFromCenter)) return 0
    return Math.max(-1, Math.min(1, distanceFromCenter))
}

// Optional, validated Theme API overrides preserve the existing motion when
// omitted; both category and Spotify browse consumers share this exact math.
function tilt(distanceFromCenter, degrees) {
    var angle = degrees === undefined ? 60 : degrees
    return -angle * boundedDistance(distanceFromCenter)
}

function cardScale(distanceFromCenter, sideScale) {
    var neighbour = sideScale === undefined ? 0.82 : sideScale
    return 1 - (1 - neighbour) * Math.abs(boundedDistance(distanceFromCenter))
}

function cardOpacity(distanceFromCenter, sideOpacity) {
    var neighbour = sideOpacity === undefined ? 0.70 : sideOpacity
    return 1 - (1 - neighbour) * Math.abs(boundedDistance(distanceFromCenter))
}

function stacking(distanceFromCenter) {
    return 100 - Math.abs(distanceFromCenter)
}
