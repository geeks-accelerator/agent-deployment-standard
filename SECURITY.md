# Security

The scorecard only reads. Every Railway call is a GraphQL query, never a write, and a guard test fails the build if a write appears in the source. It reads variable names, never values, and never reads the `railway` CLI's token file.

If you find a way it could change, harm or leak data from a fleet it audits, or from the machine that runs it, please report it privately to privacy@geeksinthewoods.com rather than opening a public issue. We'll reply within a week.

What it does to protect the machine and the data:

- Every Railway request goes through one function per transport, with a response size cap.
- The HTML report is rendered with Go's `html/template`, which escapes every value. It loads nothing from the network.
- Results files hold findings only: no snapshot, no variable values, no commit messages.

Run it only against fleets you run, or with the owner's permission.
