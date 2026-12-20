#include "annexb_splitter.hpp"

namespace freeair {
bool AnnexBAccessUnitSplitter::Push(const uint8_t *data, std::size_t size,
                                    std::vector<std::vector<uint8_t>> &output) {
    if (failed_ || (!data && size))
        return Fail();
    // At most seven bytes of lookahead: start code, NAL header, first slice bit.
    // Scan each position once even when the file is read a byte at a time.
    for (std::size_t i = 0; i < size; ++i) {
        pending_.push_back(data[i]);
        while (scan_ + 3 <= pending_.size()) {
            const auto *p = pending_.data() + scan_;
            const auto left = pending_.size() - scan_;
            std::size_t prefix = 0;
            if (!p[0] && !p[1]) {
                if (p[2] == 1)
                    prefix = 3;
                if (!p[2]) {
                    if (left == 3)
                        break;
                    if (p[3] == 1)
                        prefix = 4;
                }
            }
            if (!prefix) {
                if (scan_ == 0)
                    return Fail();
                ++scan_;
                continue;
            }
            if (left < prefix + 3)
                break;
            const auto *nal = p + prefix;
            if ((nal[0] & 0x80) || !(nal[1] & 7))
                return Fail();
            const unsigned type = nal[0] >> 1;
            const bool first = type < 32 && (nal[2] & 0x80);
            const bool leading = (type >= 32 && type <= 35) || type == 39;
            if (have_picture_ && (first || leading)) {
                if (scan_ > kMaxAccessUnitBytes)
                    return Fail();
                output.emplace_back(pending_.begin(), pending_.begin() + scan_);
                pending_.erase(pending_.begin(), pending_.begin() + scan_);
                scan_ = 0;
                have_picture_ = false;
            }
            if (type < 32 && !have_picture_ && !first)
                return Fail();
            have_picture_ = have_picture_ || first;
            scan_ += prefix + 2;
        }
        if (pending_.size() > kMaxAccessUnitBytes + 6)
            return Fail();
    }
    return true;
}

bool AnnexBAccessUnitSplitter::Finish(std::vector<std::vector<uint8_t>> &output) {
    if (failed_ || !have_picture_ || pending_.size() > kMaxAccessUnitBytes)
        return Fail();
    // Three or more remaining bytes can be trailing zeros or a truncated header.
    for (auto i = scan_; i < pending_.size(); ++i)
        if (i + 2 < pending_.size() && !pending_[i] && !pending_[i + 1] && pending_[i + 2] == 1)
            return Fail();
    output.push_back(std::move(pending_));
    Reset();
    return true;
}

void AnnexBAccessUnitSplitter::Reset() {
    pending_.clear();
    scan_ = 0;
    failed_ = have_picture_ = false;
}
} // namespace freeair
