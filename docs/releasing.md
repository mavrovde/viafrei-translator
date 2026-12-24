# Releasing

1. Commits on `main` follow [Conventional Commits](https://www.conventionalcommits.org). After CI and Security passed on `main`,
   release-please opens or updates the pull request "chore: release X.Y.Z" with `version.txt` and the changelog.
2. A maintainer merges it. release-please drafts the release and creates the annotated tag `vX.Y.Z`, and starts `release.yml` on it.
3. `release.yml` checks, builds, signs, verifies and only then tags the two images, and publishes the release page with their
   digests. Its first lines list every step.

To retry a release that failed: `gh workflow run release.yml --ref vX.Y.Z`. A version that is published is never built again.

## The packages are public, and nothing is done by hand

`ghcr.io/mavrovde/viafrei-translator-service` and `ghcr.io/mavrovde/viafrei-translator-models` are public, as this repository is.
A container package that a workflow of a public repository pushes for the first time is public from that moment, so the first
release creates both: no empty image, no sign-in and no setting before it.

`scripts/ghcr-public.sh before` stops a release before the build when somebody made a package private, and `after` asks for what was
pushed. The jobs that verify and scan have no sign-in at all, so they work as everybody would. A package that is private all the
same is made public by its owner in the package's settings; then start the release again (above).

What is pushed can be read at once and by everybody, before it is verified and has a tag. So nothing may be in an image that is not
public: `scripts/image-public.sh` looks at every file, the labels and the history, in CI and in the release, and the release looks at
the provenance too. It knows what is public (hosts, repositories) and refuses the rest.

## Settings of the repository

- Actions > General: "Allow GitHub Actions to create and approve pull requests", for release-please.
- A ruleset for `main`: pull requests only, with the checks of CI and Security required, no force push. For the models image require
  the check "Models image", not its parts: they have no fixed names when they are skipped.
- A ruleset for the tags `v*` and `ctranslate2-*`: no update and no deletion.
- Security: private vulnerability reporting, secret scanning with push protection, Dependabot alerts, code scanning by the workflows
  (default setup off).

## The parts of the models

A release converts the models in seven jobs, and each pushes its part into the package `viafrei-translator-models`, by digest and
without a tag. Everybody can pull a part who knows its digest, which the release's log names. That is allowed, because each part
carries the credits and licence texts of the models under `/licenses`, as the whole image does. An artifact, a cache or a file of a
release would be the bare model without them: `scripts/no_model_uploads.py` checks the workflows for that, and that images are
pushed to the two packages alone.

A part is built for amd64 alone and serves the arm64 image too, because it holds only data. `scripts/parts-image.test.sh` proves it in
CI with small parts and a registry on the runner.

**The parts stay and get no name.** The whole image holds a copy of all, so nobody needs them after the release, and storage of a
public package costs nothing. A tag would offer them for use. Nothing deletes them: the platforms and signatures of a released image
have no tag either, and a mistake there breaks a release that cannot be made again.

## The wheels of CTranslate2

The models image takes CTranslate2 from a release of its own in this repository (`ctranslate2-4.5.0-1`), built without CUDA. For
a new one, raise `build` in `ctranslate2/build.sh` and `RELEASE` in `ctranslate2-publish.yml`, and then:

1. Start the workflow "CTranslate2" on `main`. It builds the wheels and compares them with the published one, in parts.
2. The published wheel uses Intel MKL on Intel's processors alone, so in a run started by hand each part for amd64 needs one. A
   part that got another processor is red within seconds. When the run has ended, choose "Re-run failed jobs", again and again
   until all are green: that keeps the wheels, and every result found so far. About one runner in five was Intel's.

   ```sh
   gh run rerun "$run" --failed && gh run watch "$run"
   ```

   The last job adds up the results of all attempts. For each model the Intel runs alone count, and of several the one with most
   differing lines, also when its time was over before the end. A build that crashed or answered in two ways stays a fault: find
   the cause and start a new run.
   Do not use "Re-run all jobs": it builds new wheels, and the last job refuses results about different wheels. Start a new run.
3. Start "Publish CTranslate2" with the number of that run, the variant for amd64 and how many lines may differ from the published
   wheel (0). It refuses a run that is red, that misses a model or an Intel run, or whose source is not that of `main`,
   and wheels whose checksums are not those of the compared ones.
4. Put the wheels' addresses (`gh release view <tag> --json assets`) into `models/requirements.in` and `models/convert.in`, one per
   platform, and make both lock files anew with the command in their first lines. It adds the checksums: compare them with
   `SHA256SUMS`. Correct `NOTICE` when the wheels hold something else.

## Verifying an image

The release page holds the commands. They need no sign-in to the registry; `gh attestation verify` wants `gh` signed in to GitHub.
