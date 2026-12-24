#!/usr/bin/env bash
# Can everybody pull an image of the container registry?
#
#   scripts/ghcr-public.sh before ghcr.io/<owner>/<name>
#   scripts/ghcr-public.sh after  ghcr.io/<owner>/<name> sha256:<digest>
#
# The images are public, as this repository is: a package that its workflow
# pushes for the first time is public from that moment, and nobody has to do
# anything by hand. The release asks BEFORE it builds, because a package that was
# made private would stay so, and AFTER the push, for the digest it pushed. It
# asks without a sign-in and sends no secret.
#
# The registry's answer to a token request without a sign-in decides:
#   200  anyone may read the package             exit 0
#   401  it exists and is private                exit 1
#   403  it does not exist: before, exit 0, for this will be the first push;
#        after, exit 1
#   anything else, or no answer                  exit 2 (cannot tell)
# After the push the manifest itself must be there for everybody (200).
# CURL names the program (the self-test stubs it).
set -uo pipefail

when="${1:-}"
image="${2:-}"
digest="${3:-}"
CURL="${CURL:-curl}"
usage() {
  echo "usage: ghcr-public.sh before ghcr.io/<owner>/<name> | after ghcr.io/<owner>/<name> sha256:<digest>" >&2
  exit 2
}
[[ $image =~ ^ghcr\.io/[a-z0-9-]+/[a-z0-9._-]+$ ]] || usage
case "$when" in
  before) [[ -z $digest ]] || usage ;;
  after) [[ $digest =~ ^sha256:[0-9a-f]{64}$ ]] || usage ;;
  *) usage ;;
esac
name="${image#ghcr.io/}"

answer="$("$CURL" -q -s -w '\n%{http_code}' --max-time 15 "https://ghcr.io/token?scope=repository:$name:pull&service=ghcr.io")"
case "${answer##*$'\n'}" in
  200) ;;
  401)
    echo "::error::$image is private: nobody can pull it without a sign-in. Its owner makes it public in the package's settings (docs/releasing.md)"
    exit 1
    ;;
  403)
    if [[ $when == before ]]; then
      echo "$image does not exist yet: the first push makes it, and it is public"
      exit 0
    fi
    echo "::error::$image does not exist"
    exit 1
    ;;
  *)
    echo "::error::cannot tell whether $image is public: the registry answers ${answer##*$'\n'} to a token request"
    exit 2
    ;;
esac
if [[ $when == after ]]; then
  # The registry gives this token to anyone who asks.
  token="$(jq -r '.token // empty' <<< "${answer%$'\n'*}")"
  [[ -n $token ]] || { echo "::error::the registry gave no token for $image"; exit 2; }
  manifest="$("$CURL" -q -s -o /dev/null -w '%{http_code}' --max-time 15 -H "Authorization: Bearer $token" \
    -H 'Accept: application/vnd.oci.image.index.v1+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.docker.distribution.manifest.v2+json' \
    "https://ghcr.io/v2/$name/manifests/$digest")"
  case "$manifest" in
    200) ;;
    401 | 403 | 404)
      echo "::error::$image@$digest cannot be pulled without a sign-in: the registry answers $manifest"
      exit 1
      ;;
    *)
      echo "::error::cannot tell whether $image@$digest can be pulled: the registry answers $manifest"
      exit 2
      ;;
  esac
fi
echo "$image${digest:+@$digest} can be read by everybody"
