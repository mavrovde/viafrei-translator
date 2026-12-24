# Releasing

1. Commits on `main` follow [Conventional Commits](https://www.conventionalcommits.org). After CI and Security passed on `main`,
   release-please opens or updates the pull request "chore: release X.Y.Z" with `version.txt` and the changelog.
2. A maintainer merges it. release-please drafts the release and creates the annotated tag `vX.Y.Z`, and starts `release.yml` on it.
3. `release.yml` checks, builds, signs, verifies and only then tags the two images, and publishes the release page with their
   digests. Its first lines list every step.

To retry a release that failed: `gh workflow run release.yml --ref vX.Y.Z`. A version that is published is never built again.

## The packages are private, and that takes a step by hand

This repository is public and its images are not. **A container package that a workflow of a public repository pushes for the
first time is public from that moment.** So the workflow never creates one: `scripts/ghcr-private.sh before` stops the release
before the build when a package does not exist or can be read without signing in, and `after` asks again for what was pushed.

Once, before the first release, for each of `viafrei-translator-service` and `viafrei-translator-models`:

1. On a maintainer's computer, sign in with an account that may write packages (`docker login ghcr.io`) and push an empty image.
   A package first pushed by a person is private.

   ```sh
   name=viafrei-translator-service        # then viafrei-translator-models
   dir=$(mktemp -d)
   echo "This package is filled by the releases of viafrei-translator." > "$dir/README"
   printf 'FROM scratch\nCOPY README /README\n' > "$dir/Dockerfile"
   docker build -t "ghcr.io/mavrovde/$name:empty" "$dir"
   docker push "ghcr.io/mavrovde/$name:empty"
   ```

2. `scripts/ghcr-private.sh before "ghcr.io/mavrovde/$name"` must say that it exists and refuses a reader who is not signed in.
3. In the package's settings, under "Manage Actions access", add the repository `viafrei-translator` with the role **Write**. Do not
   connect the package to the repository in another way, and leave "Inherit access from source repository" off.
4. Run the check of step 2 again.

The images carry no `org.opencontainers.image.source` label, because the registry links a package to the repository that label
names.

The registry answers a token request without a sign-in with 200 for a public package, 401 for a private one and 403 for one that
does not exist. That is all the check needs, so it needs no secret.

What is public all the same: the signatures' log and the attestations name the images, their digests and the commit they were built
from. They hold nothing of the images' content.

## Settings of the repository

- Actions > General: "Allow GitHub Actions to create and approve pull requests", for release-please.
- A ruleset for `main`: pull requests only, with the checks of CI and Security required, no force push. For the models image require
  the check "Models image", not its parts: they have no fixed names when they are skipped.
- A ruleset for the tags `v*` and `ctranslate2-*`: no update and no deletion.
- Security: private vulnerability reporting, secret scanning with push protection, Dependabot alerts, code scanning by the workflows
  (default setup off).

## The parts of the models

A release converts the models in seven jobs, and each pushes its part into the private package `viafrei-translator-models`, by digest
and without a tag. The image holds a copy of all, so nobody needs the parts after the release. Artifacts, caches and releases of this
public repository never hold a model: others could read them. `scripts/no_model_uploads.py` checks the workflows for that, and
that images are pushed to the two private packages alone.

A part is built for amd64 alone and serves the arm64 image too, because it holds only data. `scripts/parts-image.test.sh` proves it in
CI with small parts and a registry on the runner.

To delete the parts, take the seven digests from the summary of the release's run (or of a run that failed). Delete these alone: the
platforms and signatures of a released image have no tag either. The token needs `read:packages` and `delete:packages`.

```sh
package=user/packages/container/viafrei-translator-models/versions
digest=sha256:...                      # one part
id=$(gh api --paginate "$package" --jq ".[] | select(.name == \"$digest\" and (.metadata.container.tags | length) == 0) | .id")
gh api -X DELETE "$package/$id"
```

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

The release page holds the commands. They need `docker login ghcr.io` with an account that may read the packages.
