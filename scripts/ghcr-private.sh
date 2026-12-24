#!/usr/bin/env bash
# Is a package of the container registry private?
#
#   scripts/ghcr-private.sh before ghcr.io/<owner>/<name>
#   scripts/ghcr-private.sh after  ghcr.io/<owner>/<name> sha256:<digest>
#
# The images are private, the repository is public, and a package that a
# workflow of a public repository pushes for the first time is public from that
# moment. So the release asks BEFORE it builds: the package must exist already
# (created by hand, docs/releasing.md) and refuse a reader who is not signed
# in. It asks again AFTER the push, for the digest it pushed.
#
# The registry's answer to a token request without a sign-in decides:
#   200  anyone may read the package             exit 1
#   401  it exists and is private                exit 0
#   403  it does not exist                       exit 1
#   anything else, or no answer                  exit 2 (cannot tell)
# After the push the manifest itself must be refused too (401, 403 or 404).
# CURL names the program (the self-test stubs it).
set -uo pipefail

when="${1:-}"
image="${2:-}"
digest="${3:-}"
CURL="${CURL:-curl}"
usage() {
  echo "usage: ghcr-private.sh before ghcr.io/<owner>/<name> | after ghcr.io/<owner>/<name> sha256:<digest>" >&2
  exit 2
}
[[ $image =~ ^ghcr\.io/[a-z0-9-]+/[a-z0-9._-]+$ ]] || usage
case "$when" in
  before) [[ -z $digest ]] || usage ;;
  after) [[ $digest =~ ^sha256:[0-9a-f]{64}$ ]] || usage ;;
  *) usage ;;
esac
name="${image#ghcr.io/}"
ask() { "$CURL" -q -s -o /dev/null -w '%{http_code}' --max-time 15 "$1"; }

token="$(ask "https://ghcr.io/token?scope=repository:$name:pull")"
case "$token" in
  401) ;;
  200)
    echo "::error::$image is public: anyone can read it. Make the package private in its settings, or delete it and create it by hand (docs/releasing.md)"
    exit 1
    ;;
  403)
    echo "::error::$image does not exist. Pushed from here it would become public: create the package by hand first (docs/releasing.md)"
    exit 1
    ;;
  *)
    echo "::error::cannot tell whether $image is private: the registry answers $token to a token request"
    exit 2
    ;;
esac
if [[ $when == after ]]; then
  manifest="$(ask "https://ghcr.io/v2/$name/manifests/$digest")"
  case "$manifest" in
    401 | 403 | 404) ;;
    200)
      echo "::error::$image@$digest can be pulled without a sign-in"
      exit 1
      ;;
    *)
      echo "::error::cannot tell whether $image@$digest can be pulled without a sign-in: the registry answers $manifest"
      exit 2
      ;;
  esac
fi
echo "$image exists and refuses a reader who is not signed in"
