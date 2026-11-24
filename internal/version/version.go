// Package version holds the scorecard's version. The release workflow checks
// that the release tag matches it.
package version

// Version is the scorecard's semantic version. A new required item, or a
// stricter one, is a major version: adopters pin a major version, and a new
// failure shouldn't reach them unannounced.
const Version = "0.13.0"
