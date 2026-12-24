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
- A ruleset for `main`: pull requests only, with the checks of CI and Security required, no force push.
- A ruleset for the tags `v*`: no update and no deletion.
- Security: private vulnerability reporting, secret scanning with push protection, Dependabot alerts, code scanning by the workflows
  (default setup off).

## Verifying an image

The release page holds the commands. They need `docker login ghcr.io` with an account that may read the packages.
