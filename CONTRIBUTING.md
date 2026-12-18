# Contributing to MuPiBox NG

Community contributions are welcome. Use English for code, new code comments, commit messages, pull requests and developer documentation. German-language user issues are welcome. Keep user guides on https://docs.mupibox.de; update the corresponding website documentation when behavior changes.

- Discuss major architectural changes, new providers, dependencies, privileged operations or changes to public APIs before implementation.
- Use small, focused branches and PRs. Explain the problem, implementation, risks, compatibility and tests. Include regression tests and synthetic fixtures; avoid unrelated formatting or generated noise.
- Follow AGENTS.md regardless of whether you use an AI assistant. The human contributor is accountable for the entire change.
- Never commit secrets, private addresses, personal logs, user data or screenshots with identifiers. Report vulnerabilities privately as described in SECURITY.md.
- Preserve attribution and third-party licenses. Identify the source and license of copied or generated assets and code. No new dependency or provider bypass without review.
- Before merge, pass the applicable checks, address review feedback, and complete the contributor agreement process. Do not assume a DCO alone grants commercial relicensing rights. The maintainer must verify and archive CLA acceptance before integrating external contributions.

## Contributor License Agreement (CLA)

External contributions require the [Contributor License Agreement version 1.0](CLA.md).
The agreement preserves contributor copyright and grants the rights needed
for community and separate commercial licensing. Read the
[contributor privacy notice](CONTRIBUTOR-PRIVACY.md) before accepting.

For each pull request, use the exact agreement version, SHA-256 and head
commit shown in the trusted branch's `.github/cla-policy.json` and the PR.
Each identified contributor posts an unedited comment in this format:

```text
I accept MuPiBox NG CLA <version> (<agreement SHA-256>) for revision <pull request head SHA>.
```

A new revision requires renewed acceptance. A DCO, checkbox or CI success
alone is not acceptance. Do not include private contact details in a PR.
Unidentified authors, co-authors and corporate rights require separate
maintainer review. No automatic external merge is authorized.

AI assistance is disclosed in the pull request description as described in
AGENTS.md. AI tools do not accept the agreement; the human contributor
remains responsible for AI-assisted material (CLA section 4). An AI tool
trailer passes the gate only in the project owner's own pull requests, as
described in AGENTS.md. Any other co-author trailer still requires the
separate review above.

Before merging external work, the maintainer runs the documented evidence
archive tool from a clean trusted default-branch checkout, verifies
author identities and provenance, and preserves the evidence privately.
An accepted CLA check is necessary but does not replace that review.

Public pull requests target `develop` for normal development; `main` is the stable source branch. A change being merged or accepted does not itself constitute an official release.

### Maintainer evidence procedure

From a clean checkout of the exact current remote `main` branch, create
an owner-only archive directory outside every repository (mode 0700).
Use the authenticated maintainer's GitHub CLI:

```sh
python3 -B .github/scripts/archive_cla.py <PR-number> --archive /path/to/private-cla-records
```

This command stores only the necessary evidence and exact agreement,
does not execute contributor code or change GitHub, and refuses an
existing record or changed revision. Check the record against the PR,
review rights and authorship, and merge only the verified head SHA.
Keep the archive access-restricted, include it in protected backups,
and review retention annually as described in the privacy notice.
Never upload it to a public repository or CI artifact.
