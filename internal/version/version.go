// Package version holds the scorecard's version. The release steps in
// AGENTS.md tag it, and a guard test keeps the README's pins in step.
package version

// Version is the scorecard's semantic version. From 1.0, a new required item,
// or a stricter one, is a major version: adopters pin a major version, and a
// new failure shouldn't reach them unannounced. Before 1.0 it is a minor
// version, and the CHANGELOG entry says what can newly fail.
const Version = "0.15.0"
