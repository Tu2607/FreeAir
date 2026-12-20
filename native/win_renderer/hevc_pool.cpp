#include "hevc_pool.hpp"

namespace freeair {
namespace {
// Only the start of the SPS through sub-layer ordering is needed. FFmpeg
// remains responsible for validating and decoding the complete access unit.
struct Prefix {
    uint8_t bytes[64]{};
    size_t bits = 0, pos = 0;
    bool valid = true;

    unsigned Read(unsigned n) {
        if (pos + n > bits) {
            valid = false;
            return 0;
        }
        unsigned value = 0;
        for (unsigned i = 0; i < n; ++i, ++pos)
            value = (value << 1) | ((bytes[pos / 8] >> (7 - pos % 8)) & 1);
        return value;
    }

    unsigned UE() {
        unsigned zeros = 0;
        while (!Read(1)) {
            if (!valid || ++zeros > 16) {
                valid = false;
                return 0;
            }
        }
        return (1u << zeros) - 1 + Read(zeros);
    }
};

bool CompactSPS(const uint8_t *data, size_t size) {
    Prefix p;
    unsigned zeros = 0;
    for (size_t i = 0; i < size && p.bits < sizeof(p.bytes) * 8; ++i) {
        if (zeros == 2 && data[i] == 3) {
            if (i + 1 == size || data[i + 1] > 3)
                return false;
            zeros = 0;
            continue;
        }
        zeros = data[i] == 0 ? zeros + 1 : 0;
        p.bytes[p.bits / 8] = data[i];
        p.bits += 8;
    }
    p.Read(4); // video parameter set ID
    const unsigned layers = p.Read(3);
    p.Read(1); // temporal nesting
    // Accept the simple Main10 profile_tier_level used by the Mac encoder.
    if (layers > 1 || (p.Read(8) & 31) != 2)
        return false;
    p.pos += 88; // remaining general profile, constraints and level
    if (layers && p.Read(16) != 0) // optional sub-layer profiles or levels
        return false;
    if (p.UE() > 15 || p.UE() != 1) // SPS ID, 4:2:0
        return false;
    const unsigned width = p.UE();
    const unsigned height = p.UE();
    if (!width || width > 2560 || !height || height > 1472)
        return false;
    if (p.Read(1)) // conformance window
        for (int i = 0; i < 4; ++i)
            p.UE();
    if (p.UE() != 2 || p.UE() != 2 || p.UE() > 12) // bit depths and log2 POC minus four
        return false;
    const unsigned first = p.Read(1) ? 0 : layers;
    for (unsigned i = first; i <= layers; ++i) {
        if (p.UE() != 1 || p.UE() != 0) // two DPB pictures, no reordering
            return false;
        p.UE(); // max_latency_increase_plus1
    }
    return p.valid && p.pos < p.bits;
}
} // namespace

bool CheckPool(Pool &pool, const uint8_t *data, size_t size) {
    if (pool == Pool::Standard)
        return true;
    // Three-byte start codes also match the tail of four-byte start codes.
    bool found = false;
    for (size_t i = 2; i + 1 < size; ++i) {
        if (data[i] != 1 || data[i - 1] || data[i - 2] || ((data[i + 1] >> 1) & 63) != 33)
            continue;
        const size_t nal = i + 1;
        size_t end = nal;
        while (end < size && !(end + 2 < size && !data[end] && !data[end + 1] && data[end + 2] == 1))
            ++end;
        if (end - nal < 3 || data[nal] != 66 || data[nal + 1] != 1 ||
            !CompactSPS(data + nal + 2, end - nal - 2)) {
            if (pool == Pool::Compact)
                return false;
            pool = Pool::Standard;
            return true;
        }
        found = true;
    }
    // An invalid packet without an SPS must not lock subsequent recovery
    // into the standard pool. Undecided uses the standard allocation.
    if (found)
        pool = Pool::Compact;
    return true;
}
} // namespace freeair
