#include "pcm_volume.h"
#include "pcm_ring.h"
#include <cassert>
#include <cstdlib>
#include <iostream>
using namespace sendspin_cli;
int main(int argc, char** argv) {
    assert(argc == 2);
    const int cap = std::atoi(argv[1]);
    assert(mupibox_volume_ceiling() == cap);
    uint64_t previous = 0;
    for (int i = 0; i <= 100; ++i) {
        const auto g = q32_gain_for(i, false);
        const auto v = i > cap ? cap : i;
        const double ratio = v / 100.0;
        const double expected = ratio * ratio * ratio * Q32_ONE;
        assert(g >= previous && g <= Q32_ONE);
        assert(static_cast<double>(g) - expected <= 1.0);
        assert(expected - static_cast<double>(g) <= 1.0);
        assert(q32_gain_for(i, true) == 0);
        previous = g;
    }
    int16_t samples[] = {32000, -32000, 0};
    apply_volume(reinterpret_cast<uint8_t*>(samples), sizeof(samples), 2,
                 q32_gain_for(50, false));
    if (cap >= 50) assert(samples[0] == 4000 && samples[1] == -4000);
    if (cap == 0) assert(samples[0] == 0 && samples[1] == 0);
    const auto lowered = set_mupibox_volume_ceiling(10);
    assert(lowered == (cap < 10 ? cap : 10));
    assert(q32_gain_for(100, false) == q32_gain_for(lowered, false));
    assert(set_mupibox_volume_ceiling(0) == 0);
    int16_t queued[] = {32767, -32768, 1234};
    apply_volume(reinterpret_cast<uint8_t*>(queued), sizeof(queued), 2, q32_gain_for(100, false));
    assert(queued[0] == 0 && queued[1] == 0 && queued[2] == 0);
    // Queue unscaled frames before lowering the cap, then simulate the
    // consumer callback. This is a ring/PCM regression, not a physical
    // downstream PipeWire/hardware-buffer drain test.
    PcmRingBuffer ring;
    ring.reset(65);
    const int16_t raw[] = {32000, -32000, 16000, -16000};
    assert(ring.write(reinterpret_cast<const uint8_t*>(raw), sizeof(raw)) == sizeof(raw));
    assert(set_mupibox_volume_ceiling(0) == 0);
    int16_t output[4] = {1, 1, 1, 1};
    assert(ring.read(reinterpret_cast<uint8_t*>(output), sizeof(output)) == sizeof(output));
    apply_volume(reinterpret_cast<uint8_t*>(output), sizeof(output), 2, q32_gain_for(100, false));
    for (auto sample : output) assert(sample == 0);
    assert(set_mupibox_volume_ceiling(100) == cap);
    assert(mupibox_volume_ceiling() == cap);
    std::cout << "MuPiBox cubic PCM and ceiling " << cap << " verified\n";
}
