#include "annexb_splitter.hpp"
#include <algorithm>
#include <cstdio>
#include <cstdlib>

using Bytes = std::vector<uint8_t>;
using Pictures = std::vector<Bytes>;
#define CHECK(expr)                                                                                          \
    do {                                                                                                     \
        if (!(expr)) {                                                                                       \
            std::fprintf(stderr, "failed line %d: %s\n", __LINE__, #expr);                                   \
            std::exit(1);                                                                                    \
        }                                                                                                    \
    } while (false)

static bool Split(const Bytes &bytes, size_t chunk, Pictures &out) {
    freeair::AnnexBAccessUnitSplitter s;
    for (size_t i = 0; i < bytes.size(); i += chunk)
        if (!s.Push(bytes.data() + i, std::min(chunk, bytes.size() - i), out))
            return false;
    return s.Finish(out);
}

int main() {
    const Bytes idr{0, 0, 0, 1, 64, 1, 5, 0, 0, 1, 66, 1, 5, 0, 0, 1, 68, 1, 5, 0, 0, 1, 38, 1, 128};
    const Bytes multi{0, 0, 1, 2, 1, 128, 0, 0, 1, 2, 1, 64, 0, 0, 1, 80, 1, 4};
    const Bytes p{0, 0, 0, 1, 2, 1, 128};
    const Bytes last{0, 0, 1, 78, 1, 4, 0, 0, 1, 40, 1, 128, 0, 0, 0};
    const Pictures expected{idr, multi, p, p, idr, last};
    Bytes stream;
    for (const auto &au : expected)
        stream.insert(stream.end(), au.begin(), au.end());
    for (size_t chunk = 1; chunk <= stream.size(); ++chunk) {
        Pictures out;
        CHECK(Split(stream, chunk, out) && out == expected);
    }
    for (const auto &bad : Pictures{{},
                                    {1, 2, 3},
                                    {0, 0, 1},
                                    {0, 0, 1, 64, 1, 4},
                                    {0, 0, 1, 2, 1, 0},
                                    {0, 0, 1, 2, 1, 128, 0, 0, 1, 38},
                                    {0, 0, 1, 2, 0, 128}}) {
        Pictures out;
        CHECK(!Split(bad, 1, out));
    }
    auto big = p;
    big.resize(freeair::kMaxAccessUnitBytes, 5);
    Bytes both = big;
    both.insert(both.end(), p.begin(), p.end());
    Pictures out;
    CHECK(Split(both, 65536, out) && out.size() == 2 && out[0] == big && out[1] == p);
    big.push_back(5);
    CHECK(!Split(big, 65536, out));
}
