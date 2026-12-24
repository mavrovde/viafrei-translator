# Releasing

1. Commits on `main` follow [Conventional Commits](https://www.conventionalcommits.org). After CI and Security passed on `main`,
   release-please opens or updates the pull request "chore: release X.Y.Z" with `version.txt` and the changelog.
2. A maintainer merges it. release-please drafts the release and creates the annotated tag `vX.Y.Z`, and starts `release.yml` on it.
3. `release.yml` builds the two images, tests them, pushes the very images it tested, signs them, sets the tags and publishes the
   release page with their digests.

To retry a release that failed: `gh workflow run release.yml --ref vX.Y.Z`. A version that is published is never built again.

## The images are public

`ghcr.io/mavrovde/viafrei-translator-service` and `ghcr.io/mavrovde/viafrei-translator-models` are public, as this repository is: a
package that a workflow of a public repository pushes for the first time is public from that moment. Nothing is done by hand.

What is pushed can be read by everybody at once, so everything is tested before: the service answers, all 21 models translate, Trivy
finds nothing that has a fix, and `scripts/image_public.py` finds no secret, no private name and no missing licence text in any
layer. The tag `candidate` is the last image that passed these tests; use a version. At the end the release pulls both images without a
sign-in. When that fails, somebody made a package private: open it in its settings and re-run the last job.

## Settings of the repository

- Actions > General: "Allow GitHub Actions to create and approve pull requests", for release-please.
- A ruleset for `main`: pull requests only, with the checks of CI and Security required, no force push. "Models image" is
  green in seconds when nothing it is made of changed.
- A ruleset for the tags `v*` and `ctranslate2-*`: no update and no deletion.
- Security: private vulnerability reporting, secret scanning with push protection, Dependabot alerts, code scanning by the workflows
  (default setup off).

## The wheels of CTranslate2

The models image takes CTranslate2 from a release of its own in this repository (`ctranslate2-4.5.0-1`), built without CUDA. For
a new one, raise `build` in `ctranslate2/build.sh` and `RELEASE` in `ctranslate2-publish.yml`, and then:

1. Start the workflow "CTranslate2" on `main`. It builds the wheels and compares them with the published one, in parts.
2. The published wheel uses Intel MKL on Intel's processors alone, so in a run started by hand each part needs one. A
   part that got another processor is red within seconds. When the run has ended, choose "Re-run failed jobs", again and again
   until all are green: that keeps the wheels, and every result found so far. About one runner in five was Intel's.

   ```sh
   gh run rerun "$run" --failed && gh run watch "$run"
   ```

   The last job adds up the results of all attempts. For each model the Intel runs alone count, and of several the one with most
   differing lines, also when its time was over before the end. A build that crashed or answered in two ways stays a fault: find
   the cause and start a new run.
   Do not use "Re-run all jobs": it builds new wheels, and the last job refuses results about different wheels. Start a new run.
3. Start "Publish CTranslate2" with the number of that run, the variant and how many lines may differ from the published
   wheel (0). It refuses a run that is red, that misses a model or an Intel run, or whose source is not that of `main`,
   and wheels whose checksums are not those of the compared ones.
4. Put the wheel's address (`gh release view <tag> --json assets`) into `models/requirements.in` and `models/convert.in`, and make both lock files anew with the command in their first lines. It adds the checksums: compare them with
   `SHA256SUMS`. Correct `NOTICE` when the wheels hold something else.

## Verifying an image

The release page holds the commands. They need no sign-in to the registry; `gh attestation verify` wants `gh` signed in to GitHub.
