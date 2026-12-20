#pragma once

#include <cstddef>
#include <cstdint>
#include <vector>

namespace freeair {
constexpr std::size_t kMaxAccessUnitBytes = 8u * 1024u * 1024u;

class AnnexBAccessUnitSplitter {
  public:
    // Incrementally consume bytes. Complete access units are appended to output;
    // incomplete trailing data remains bounded in the splitter.
    bool Push(const uint8_t *data, std::size_t size, std::vector<std::vector<uint8_t>> &output);
    bool Finish(std::vector<std::vector<uint8_t>> &output);
    void Reset();

  private:
    std::vector<uint8_t> pending_;
    bool Fail() {
        failed_ = true;
        return false;
    }
    std::size_t scan_ = 0;
    bool have_picture_ = false;
    bool failed_ = false;
};
} // namespace freeair
