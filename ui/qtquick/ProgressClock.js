.pragma library

// Reconcile a periodically sampled playback position with a continuously moving UI
// clock. A backend snapshot may be up to one Tick old (and incur HTTP latency), so
// replacing the UI anchor on every poll makes the seek thumb jump backwards.
function clampPosition(position, duration) {
    var value = Number(position)
    if (!isFinite(value)) value = 0
    value = Math.max(0, value)
    return duration > 0 ? Math.min(value, duration) : value
}

function reset(sample, now, playing, identity, duration) {
    var position = clampPosition(sample, duration)
    return {
        position: position, time: now, rate: 1,
        sample: position, playing: !!playing, identity: identity
    }
}

function positionAt(clock, now, duration) {
    if (!clock) return 0
    var elapsed = Math.max(0, (now - clock.time) / 1000)
    var position = clock.position + (clock.playing ? elapsed * clock.rate : 0)
    return clampPosition(position, duration)
}

function reconcile(clock, sample, now, playing, identity, duration, explicitChange) {
    var measured = clampPosition(sample, duration)
    if (!clock || explicitChange || !playing || !clock.playing
            || clock.identity !== identity || now < clock.time) {
        return reset(measured, now, playing, identity, duration)
    }

    var elapsed = Math.max(0, (now - clock.time) / 1000)
    var predicted = positionAt(clock, now, duration)
    var drift = measured - predicted
    var sampleDelta = measured - clock.sample

    // A large discontinuity is a real seek (including one initiated by a
    // different controller), a loop, or a replacement of the current stream.
    // Small negative deltas can instead be stale/out-of-order status snapshots.
    if (Math.abs(drift) > 1.7 || sampleDelta < -0.85
            || sampleDelta > elapsed + 1.7) {
        return reset(measured, now, playing, identity, duration)
    }

    // Never pull the thumb backwards for ordinary sample jitter. A slight
    // temporary rate adjustment converges toward the player without a jump.
    // Forward corrections are capped too, avoiding visible forward hops.
    var position = clampPosition(predicted + Math.min(0.2, Math.max(0, drift)), duration)
    var rate = drift < 0
            ? Math.max(0.65, 1 + drift * 0.45)
            : Math.min(1.15, 1 + Math.max(0, drift - 0.2) * 0.25)
    return {
        position: position, time: now, rate: rate,
        sample: measured, playing: true, identity: identity
    }
}
