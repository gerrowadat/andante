# Releasing

A release runs the full suite and publishes nothing until it passes, and that includes the tag.
`release.yml` does the work, and `scripts/release.sh` starts it.

## Cutting a Release

1. In a PR, move `CHANGELOG.md`'s `[Unreleased]` entries into a section for the
   new version, such as `## [0.1.0] - 2026-11-05`, and merge it. `release.sh`
   refuses to run without that section, and its text becomes the release notes.
2. On a clean `main`, level with `origin`, run:

   ```sh
   scripts/release.sh patch   # or minor, major, or an explicit vX.Y.Z
   ```

The script needs an authenticated `gh`. It works out the version from the latest `vX.Y.Z` tag,
runs `make test lint`, dispatches `release.yml` with the version and commit, and watches the run.

## What Each Job Does

| Job | Runs on | What it does |
|---|---|---|
| `full-suite` | Every release and dry run | Checks the version and commit, runs everything `ci.yml` runs, `make e2e` and `build-dist.sh` twice to prove the archives are reproducible, smoke-tests the archives, generates the SBOM |
| `publish` | Publishing only | Attests build provenance over the archives, `SHA256SUMS` and the SBOM, creates the tag, creates the GitHub release with the archives, `SHA256SUMS` and the SBOM |
| `image` | Publishing only | Scans a linux/amd64 build with Trivy, failing on fixable CRITICAL or HIGH findings, then pushes linux/amd64 and linux/arm64 to `ghcr.io/gerrowadat/andante` tagged `X.Y.Z` and `X.Y`, and attests its build provenance |

Publishing means `publish=true` on a dispatch, or a pushed `vX.Y.Z` tag, and either runs the whole
suite first.

Pull requests don't run any of this. `ci.yml` and `e2e.yml` cover what the code does, and building and
checking the release files only happens here, when a release is on the way. So packaging can go stale
between releases, and the first you'd hear of it is a dry run.

A dispatch without `publish=true` is that dry run: it runs the suite and publishes nothing. Do one
before cutting a release, and on a branch that changes `release.yml`, `scripts/build-dist.sh` or
anything else that packaging depends on:

```sh
gh workflow run release.yml --ref my-branch -f publish=false
```

## Verifying an Artifact

Download the archives and `SHA256SUMS` into one directory, then:

```sh
gh attestation verify SHA256SUMS --repo gerrowadat/andante
sha256sum -c SHA256SUMS
```

Every file a release carries (each archive, `SHA256SUMS` and the SBOM) has its own attestation, so
you can check a single archive directly with `gh attestation verify <file> --repo gerrowadat/andante`.
An attestation is signed through Sigstore with the release workflow's identity: it says the file was
built by `release.yml` in this repository, at the tagged commit. Releases up to 0.2.2 attest only
the archives.

`gh attestation` needs a recent `gh`. The 2.45 that Ubuntu 24.04 ships doesn't have it, so install
from [GitHub's apt repo](https://github.com/cli/cli/blob/trunk/docs/install_linux.md).

The archives are reproducible. `scripts/build-dist.sh` at the tagged commit, with the same
`VERSION` and the Go toolchain named in `go.mod`, produces identical files. Pass the full commit
as `COMMIT` if you build from anything other than a checkout of it.

The image has a signed provenance attestation too, stored with GitHub and pushed to the registry
beside it:

```sh
gh attestation verify oci://ghcr.io/gerrowadat/andante:0.3.0 --repo gerrowadat/andante
```

Images up to 0.2.2 don't have one, and `gh attestation verify` answers 404 for them. BuildKit also
attaches its own SBOM and provenance to the image index. Those are unsigned, but they list what went
into the image:

```sh
docker buildx imagetools inspect ghcr.io/gerrowadat/andante:0.3.0
```

## Re-running a Failed Release

If `full-suite` failed, nothing was published. Fix the problem through a PR, merge it, and run
`release.sh` again for the same version.

If `publish` or `image` failed, the tag and possibly the release exist, and `release.sh` refuses a
version whose tag exists. Look at what the run published first:

- If the failure is transient, re-run the failed jobs with `gh run rerun <run-id> --failed`. The
  tag step accepts a tag already at this commit. A release that already exists makes
  `gh release create` fail, so delete it first with `gh release delete vX.Y.Z` if it was created.
- If the commit itself is bad, leave the tag alone, fix the problem through a PR, and release the
  next patch version.
