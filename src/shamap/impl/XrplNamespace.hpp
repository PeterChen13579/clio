#pragma once

// libxrpl 3.x renamed namespace `ripple` to `xrpl` and now ships its own `xrpl::SHAMap`.
// This trimmed SHAMap copy stays in namespace `ripple` so its classes cannot clash with libxrpl's,
// and reaches the libxrpl types it builds on (uint256, Slice, Serializer, ...) through this
// directive. Names declared in `ripple` still win over same-named ones in `xrpl` during unqualified
// lookup.
namespace xrpl {
}

namespace ripple {
using namespace xrpl;  // NOLINT(google-build-using-namespace)
}  // namespace ripple
