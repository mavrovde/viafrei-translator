#!/usr/bin/env bash
# Self-test of ghcr-private.sh with a stubbed registry; it asks no network.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 2
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cat > "$work/curl" <<'EOF'
#!/usr/bin/env bash
url="${*: -1}"
case "$url" in
  "https://ghcr.io/token?scope=repository:o/n:pull") printf '%s' "$TOKEN" ;;
  "https://ghcr.io/v2/o/n/manifests/sha256:"*) printf '%s' "$MANIFEST" ;;
  *) echo "asked $url" >&2; exit 9 ;;
esac
EOF
chmod +x "$work/curl"
digest="sha256:$(printf 'a%.0s' {1..64})"
bad=0 n=0
expect() { # exit, token, manifest, arguments
  local want=$1 token=$2 manifest=$3 got
  shift 3
  n=$((n + 1))
  TOKEN=$token MANIFEST=$manifest CURL="$work/curl" bash scripts/ghcr-private.sh "$@" > "$work/out" 2>&1
  got=$?
  if [[ $got != "$want" ]]; then
    echo "FAIL: token $token, manifest $manifest, '$*': exit $got, not $want: $(cat "$work/out")"
    bad=$((bad + 1))
  fi
}
image=ghcr.io/o/n
expect 0 401 - before $image
expect 1 200 - before $image
expect 1 403 - before $image
expect 2 500 - before $image
expect 2 000 - before $image
expect 0 401 401 after $image "$digest"
expect 0 401 404 after $image "$digest"
expect 1 401 200 after $image "$digest"
expect 1 200 200 after $image "$digest"
expect 1 403 404 after $image "$digest"
expect 2 401 503 after $image "$digest"
expect 2 401 401 after $image
expect 2 401 401 after $image sha256:abc
expect 2 401 401 before $image "$digest"
expect 2 401 401 before docker.io/o/n
expect 2 401 401
echo "ghcr-private: $((n - bad)) of $n cases hold"
[[ $bad == 0 ]]
