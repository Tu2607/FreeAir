#include "hevc_pool.hpp"
#include <cstdio>
#include <cstdlib>
#include <vector>

using freeair::CheckPool;
using freeair::Pool;
using Bytes = std::vector<uint8_t>;

static void Check(bool ok, int line) {
    if (!ok) {
        std::fprintf(stderr, "Pool check failed at line %d\n", line);
        std::exit(1);
    }
}
#define CHECK(expr) Check((expr), __LINE__)

static Pool Initial(const Bytes &data) {
    Pool pool = Pool::Undecided;
    CHECK(CheckPool(pool, data.data(), data.size()));
    return pool;
}

int main() {
    // Synthetic Main10 SPS prefix with emulation prevention, two temporal
    // layers, 2560x1440, two DPB pictures and no output reordering.
    Bytes small{0,0,0,1, 0x42,1, 3,2,0x20,0,0,3,0,0xb0,0,0,3,0,0,3,0,0xb7,0,0,
                0xa0,1,0x40,0x20,5,0xa1,0x36,0x20,0xbb,0x91};
    CHECK(Initial(small) == Pool::Compact);
    for (size_t n = 0; n < 33; ++n)
        CHECK(Initial(Bytes(small.begin(), small.begin() + n)) != Pool::Compact);
    Bytes unsupported = small;
    unsupported[6] = 5; // three temporal layers
    CHECK(Initial(unsupported) == Pool::Standard);
    Bytes damaged = small;
    damaged[12] = 4; // invalid emulation prevention
    CHECK(Initial(damaged) == Pool::Standard);
    Bytes larger = small;
    larger[32] = 0xfb; // max_dec_pic_buffering_minus1 = 2
    CHECK(Initial(larger) == Pool::Standard);
    Bytes reordered = small;
    reordered[32] = 0x9b;
    CHECK(Initial(reordered) == Pool::Standard);
    Bytes mixed = small;
    mixed.insert(mixed.end(), larger.begin(), larger.end());
    CHECK(Initial(mixed) == Pool::Standard);
    small.erase(small.begin());
    CHECK(Initial(small) == Pool::Compact);
    Pool pool = Pool::Compact;
    const Bytes slice{0,0,1,2,1,128};
    CHECK(Initial(slice) == Pool::Undecided);
    CHECK(CheckPool(pool, slice.data(), slice.size()) && pool == Pool::Compact);
    CHECK(CheckPool(pool, small.data(), small.size()) && pool == Pool::Compact);
    CHECK(!CheckPool(pool, larger.data(), larger.size()));
    CHECK(!CheckPool(pool, small.data(), 6));
    pool = Pool::Undecided;
    CHECK(CheckPool(pool, slice.data(), slice.size()));
    CHECK(CheckPool(pool, small.data(), small.size()) && pool == Pool::Compact);
    pool = Pool::Standard;
    CHECK(CheckPool(pool, small.data(), small.size()) && pool == Pool::Standard);
}
