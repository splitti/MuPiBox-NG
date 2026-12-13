"""Calculate a conservative EQ preamp for the 8-band PipeWire filter chain.

Estimates the combined peaking/shelving biquad response at 48 kHz and reserves
extra headroom before the boost can saturate a full-scale signal. It is not a
true peak limiter and cannot repair already-clipped source audio.
"""
import math

FREQUENCIES = (60, 120, 250, 500, 1000, 2000, 4000, 8000)
SAMPLE_RATE = 48000.0


def biquad_coefficients(index, gain):
    frequency = FREQUENCIES[index]
    w0 = 2.0 * math.pi * frequency / SAMPLE_RATE
    cosw = math.cos(w0)
    sinw = math.sin(w0)
    a = 10.0 ** (gain / 40.0)
    if index not in (0, 7):
        alpha = sinw / 2.0
        return (
            (1 + alpha * a, -2 * cosw, 1 - alpha * a),
            (1 + alpha / a, -2 * cosw, 1 - alpha / a),
        )
    # RBJ shelving filter with slope S=1 (PipeWire's Q=1 at these endpoints).
    alpha = sinw * math.sqrt(2) / 2.0
    root = 2 * math.sqrt(a) * alpha
    if index == 0:
        return (
            (a * ((a + 1) - (a - 1) * cosw + root),
             2 * a * ((a - 1) - (a + 1) * cosw),
             a * ((a + 1) - (a - 1) * cosw - root)),
            ((a + 1) + (a - 1) * cosw + root,
             -2 * ((a - 1) + (a + 1) * cosw),
             (a + 1) + (a - 1) * cosw - root),
        )
    return (
        (a * ((a + 1) + (a - 1) * cosw + root),
         -2 * a * ((a - 1) + (a + 1) * cosw),
         a * ((a + 1) + (a - 1) * cosw - root)),
        ((a + 1) - (a - 1) * cosw + root,
         2 * ((a - 1) - (a + 1) * cosw),
         (a + 1) - (a - 1) * cosw - root),
    )


def effective_preamp(preamp, bands):
    """Return the gain to send to the DSP, leaving the user preset unchanged."""
    filters = [biquad_coefficients(i, gain)
               for i, gain in enumerate(bands) if abs(gain) > 1e-9]
    if not filters:
        return min(float(preamp), 0.0)
    max_db = 0.0
    # Logarithmic sampling includes each band's neighborhood, 20–20 kHz.
    for i in range(256):
        hz = 20.0 * (1000.0 ** (i / 255.0))
        angle = 2.0 * math.pi * hz / SAMPLE_RATE
        c1, s1 = math.cos(angle), math.sin(angle)
        c2, s2 = math.cos(2 * angle), math.sin(2 * angle)
        total_db = 0.0
        for numerator, denominator in filters:
            n = math.hypot(numerator[0] + numerator[1] * c1 + numerator[2] * c2,
                           numerator[1] * s1 + numerator[2] * s2)
            d = math.hypot(denominator[0] + denominator[1] * c1 + denominator[2] * c2,
                           denominator[1] * s1 + denominator[2] * s2)
            if n > 0 and d > 0:
                total_db += 20 * math.log10(n / d)
        max_db = max(max_db, total_db)
    # Half a dB of extra margin for interpolation and small coefficient drift.
    required = math.ceil((max_db + 0.5) * 2) / 2 if max_db > 0.05 else 0.0
    return min(float(preamp), -required)
