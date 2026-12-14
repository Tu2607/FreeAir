//go:build (freeair_001d && (freeair_001e || freeair_001f)) || (freeair_001e && freeair_001f)

package discovery

// Fail compilation when more than one experimental record profile is selected.
var _ = cannot_combine_freeair_diagnostic_tags
