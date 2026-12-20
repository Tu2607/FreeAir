#pragma once
#include <cstddef>
#include <cstdint>

namespace freeair {
enum class Pool { Undecided, Standard, Compact };

// Call before submitting each Annex-B picture. A false result requires reconfiguration.
bool CheckPool(Pool &pool, const uint8_t *data, size_t size);
} // namespace freeair
