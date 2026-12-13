# Contributing to MuPiBox NG

Community contributions are welcome. Use English for code, new code comments, commit messages, pull requests and developer documentation. German-language user issues are welcome. Keep user guides on https://docs.mupibox.de; update the corresponding website documentation when behavior changes.

- Discuss major architectural changes, new providers, dependencies, privileged operations or changes to public APIs before implementation.
- Use small, focused branches and PRs. Explain the problem, implementation, risks, compatibility and tests. Include regression tests and synthetic fixtures; avoid unrelated formatting or generated noise.
- Follow AGENTS.md regardless of whether you use an AI assistant. The human contributor is accountable for the entire change.
- Never commit secrets, private addresses, personal logs, user data or screenshots with identifiers. Report vulnerabilities privately as described in SECURITY.md.
- Preserve attribution and third-party licenses. Identify the source and license of copied or generated assets and code. No new dependency or provider bypass without review.
- Before merge, pass the applicable checks, address review feedback, and complete the contributor agreement process. Do not assume a DCO alone grants commercial relicensing rights. The maintainer must finalize and approve the CLA before accepting contributions under the dual-licensing model.

## Contributor License Agreement (CLA)

The project will require explicit acceptance of a versioned contributor
agreement before any external contribution is integrated. The agreement
must preserve the contributor's copyright and provide the rights needed
for the project's community and separate commercial licensing models.
Every contributor whose copyrightable work is included must be covered,
including co-authors and contributors acting for an employer where relevant.

The [draft agreement](CLA.md) and automated CLA check are included. The
check blocks external contributions until the final agreement is approved.
Until then, external contributions must not be merged or imported into
the project's development tree under the dual-licensing model. A DCO,
a pull request checkbox or CI success alone is not acceptance of a CLA.
After activation, each identified contributor must accept the exact agreement
version and pull request revision using this GitHub comment format (the maintainer supplies the final agreement version, SHA-256 and exact revision):

```text
I accept MuPiBox NG CLA <version> (<agreement SHA-256>) for revision <pull request head SHA>.
```

Do not post this comment while the agreement remains a draft.
The maintainer must separately resolve co-authorship, employer rights and
third-party content before integration. No automated merge is authorized.

Public pull requests are reviewed and imported into the private development process. A change being merged or accepted does not itself constitute an official release.
