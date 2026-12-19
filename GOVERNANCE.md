# Governance

Everstack is currently a maintainer-led open-source project.

## Roles

- **Users** run Everstack and participate in issues and discussions.
- **Contributors** submit documentation, tests, fixes, integrations, and design
  proposals.
- **Maintainers** review changes, manage releases, uphold security boundaries,
  and decide what enters the project.

Maintainer status is earned through sustained, constructive contributions and
sound judgment. Existing maintainers invite new maintainers; there is no paid
or automatic path to the role.

## Decisions

Small and reversible changes are decided through pull-request review. Changes
to public APIs, persistence formats, security boundaries, or major architecture
should begin as a GitHub Discussion or design issue before implementation.
Maintainers seek consensus, but retain final responsibility for project scope,
security, compatibility, and release quality.

Commercial roadmap commitments do not override the Apache 2.0 license of
code already published in the public repository.
[LICENSING.md](./LICENSING.md) states the licence terms. Edition boundaries are
documented in [EDITIONS.md](./EDITIONS.md).

## Repository synchronization

[Public commits](https://github.com/everstacklabs/everstack/commits/master/)
record changes to Community Edition. Open issues and pull requests here.
Contributors keep their commits and attribution in the public history.
Maintainers bring accepted contributions back into the shared source. The
next export stops if it would overwrite a public change that has yet to be
incorporated.

For changes developed in the shared codebase, maintainers select the public
files and review the exported tree. Each export becomes a new commit on top
of public history. It can combine several development changes. Private Git
history, including earlier versions of files, commit messages and author
details, stays separate.

Use the [release notes](https://github.com/everstacklabs/everstack/releases)
or [compare two tags](https://github.com/everstacklabs/everstack/compare)
to see what changed between versions.

## Conduct and security

Participation is governed by [CODE_OF_CONDUCT.md](./CODE_OF_CONDUCT.md).
Security reports follow [SECURITY.md](./SECURITY.md), not public issue threads.
