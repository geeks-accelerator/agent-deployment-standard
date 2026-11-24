# Contributing

The standard gets better when a project finds a better practice and sends it back. Issues and pull requests are welcome.

## What belongs in the standard

- **Most projects should do it.** A practice that suits one or two projects goes under "Considered and left out", with the reason.
- **Its level has a stated reason.** Required means it prevents an outage, data loss, a security exposure, a silent deploy failure or runaway cost, or keeps config honest.
- **It rests on evidence:** measured configuration, an incident, a before-and-after, or a provider's documentation cited in §14 with the date it was read.

## Changing a check

1. Describe the item in STANDARD.md first: its ID, level, reason and "done when", plus its row in the §13 checklist. The tests fail if the code and the checklist disagree.
2. Implement it in `internal/audit/`, with a table test: a passing case, a failing case, a declined case and a "not checked" case.
3. Keep it read-only and dependency-free.
4. Run `go vet ./...` and `go test ./...`, then run the scorecard against a real fleet and read the output for false results.
5. Add a CHANGELOG entry. From 1.0, a new required item, or a stricter one, is a major version. Before 1.0 it is a minor version, and the entry says what can newly fail.

## Writing

Plain, direct sentences. No em dashes. Examples use `[placeholders]` and synthetic names, never a real project's.
