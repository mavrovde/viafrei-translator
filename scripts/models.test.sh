#!/usr/bin/env bash
# models.test.sh — the model server's self-test.
#
# Runs models/test_translator.py (stdlib unittest: no model, no network,
# ctranslate2 and sentencepiece never imported) and asserts it RAN the expected
# number of tests: a unittest file that collects nothing reports OK. Also:
# models.json parses and pins twenty-one models (one route per language), every
# file by a hash; the image's Dockerfile builds from it and copies no model
# from the checkout.
#
#   --mutations   plants faults in a COPY of the server, one at a time, and each
#                 must turn the suite red.
#
# Exit 1: checked and wrong. Exit 2: could not check (no python3 or jq, no tests ran).
set -uo pipefail
HERE="$(cd "$(dirname "$0")" && pwd -P)"
ROOT="$(cd "$HERE/.." && pwd -P)"
SRC="$ROOT/models"
EXPECTED_TESTS=58

pass=0; fail=0
check() { if [ "$2" -eq 0 ]; then pass=$((pass + 1)); else fail=$((fail + 1)); printf '  ✗ %s\n' "$1"; fi; }
refuse() { echo "✗ models: could not check — $1"; exit 2; }
command -v python3 > /dev/null 2>&1 || refuse "python3 is not on PATH"
command -v jq > /dev/null 2>&1 || refuse "jq is not on PATH"
for f in server.py fetch_models.py smoke.py licences.py test_translator.py test_licences.py models.json Dockerfile; do
  [ -f "$SRC/$f" ] || refuse "models/$f is missing"
done

run_suite() { # $1 = directory holding the service; prints unittest's tail, returns its status
  python3 -I -B -m unittest discover -s "$1" -p 'test_*.py' 2>&1
}

out="$(run_suite "$SRC")"; st=$?
ran="$(printf '%s\n' "$out" | sed -nE 's/^Ran ([0-9]+) tests? .*/\1/p' | tail -1)"
[ -n "$ran" ] || { printf '%s\n' "$out" | tail -20; refuse "the unittest run printed no 'Ran N tests' line"; }
check "the unit tests pass ($ran ran)" "$st"
[ "$ran" -eq "$EXPECTED_TESTS" ]; check "exactly $EXPECTED_TESTS unit tests ran (got $ran) — a test added or lost moves this number" $?
[ "$st" -eq 0 ] || printf '%s\n' "$out" | grep -E '^(FAIL|ERROR|AssertionError)' | head -10

python3 -I -B - "$SRC/models.json" <<'PY'
import json, re, sys
m = json.load(open(sys.argv[1]))["models"]
assert sorted(m) == ["opus-mt-de-bg", "opus-mt-de-cs", "opus-mt-de-da", "opus-mt-de-el", "opus-mt-de-en", "opus-mt-de-es", "opus-mt-de-fr", "opus-mt-de-hr", "opus-mt-de-hu", "opus-mt-de-it", "opus-mt-de-lt", "opus-mt-de-nl", "opus-mt-de-pl", "opus-mt-de-uk", "opus-mt-en-ro", "opus-mt-en-ru", "opus-mt-en-sk", "opus-mt-en-zls", "opus-mt-tc-big-en-lv", "opus-mt-tc-big-en-pt", "opus-mt-tc-big-en-tr"], sorted(m)
for n, x in m.items():
    assert re.fullmatch(r"[0-9a-f]{40}", x["revision"]), n
    assert x["repo"] == "Helsinki-NLP/" + n, n
    for f, s in x["files"].items():
        assert re.fullmatch(r"[0-9a-f]{64}", s.get("sha256", "")), (n, f)
        assert isinstance(s["size"], int) and s["size"] > 0, (n, f)
    assert {"pytorch_model.bin", "source.spm", "target.spm", "config.json"} <= set(x["files"]), n
PY
check "models.json pins twenty-one models, each by a 40-hex commit and every file by a hash and a size" $?

grep -qx 'RUN python fetch_models.py' "$SRC/Dockerfile"; check "the image is built from models.json through fetch_models.py" $?
! grep -vE -- '--from=convert ' "$SRC/Dockerfile" | grep -cE '^COPY .*(\.bin|\.spm|/models)' > /dev/null; check "no model file is copied from the checkout into the image" $?
grep -qE '^FROM python:[0-9.]+-slim-bookworm@sha256:[0-9a-f]{64}' "$SRC/Dockerfile"; check "the base image is pinned by digest" $?
grep -qE '^USER translator$' "$SRC/Dockerfile"; check "the service does not run as root" $?
grep -qE '^RUN python /tmp/licences\.py ' "$SRC/Dockerfile" && grep -qE '^ARG RELEASE=$' "$SRC/Dockerfile" && grep -qF -- 'build "$MODELS" models --build-context papers=. --build-arg RELEASE=1' "$ROOT/.github/workflows/release.yml"; check "the image's build collects the licence texts, and a release's refuses the CUDA runtime" $?
[ "$(grep -E 'pip install' "$SRC/Dockerfile" | grep -cvF 'pip install --no-index --no-deps --force-reinstall "$1"')" -eq 2 ] && [ "$(grep -cE 'pip install --require-hashes --only-binary :all: -r ' "$SRC/Dockerfile")" -eq 2 ]; check "both stages install from a lock with hashes, and else only a wheel given to the build" $?
tools="$(python3 -I -B "$ROOT/ctranslate2/test_tools.py" 2>&1)" && grep -qx 'OK' <<< "$tools" && grep -qE '^Ran 25 tests' <<< "$tools"; check "the tests of ctranslate2's check and comparison (25 ran)" $?
images="$(python3 -I -B "$HERE/compare_images.test.py" 2>&1)" && grep -qx 'OK' <<< "$images" && grep -qE '^Ran 6 tests' <<< "$images"; check "the tests of the comparison of two images (6 ran)" $?
public="$(python3 -I -B "$HERE/image_public.test.py" 2>&1)" && grep -qx 'OK' <<< "$public" && grep -qE '^Ran 9 tests' <<< "$public"; check "the tests of what an image may show to everybody (9 ran)" $?
n="$(sed -nE 's/^ +part: \[.*, ([0-9]+)\]$/\1/p' "$ROOT/.github/workflows/ctranslate2.yml")"
parts() { local i; for i in $(seq 1 "$n"); do "$HERE/models-part.sh" "$i" "$n" || return; done | jq -s "$1"; }
whole="$(parts 'map(.models) | add' | jq -S .)" && [ "$whole" = "$(jq -S .models "$SRC/models.json")" ]; check "the comparison's $n parts hold every model as it is pinned" $?
[ "$(parts 'all(.[]; .models | any(.[]; .src == "en") and (has("opus-mt-de-en") | not) | not)')" = true ]; check "a part with a route through English holds the model into English" $?
! "$HERE/models-part.sh" 8 7 > /dev/null 2>&1; check "a part that is none is refused" $?
[ "$(grep -c '__pycache__' <(find "$SRC" -name __pycache__) )" -eq 0 ]; check "the run left no __pycache__ in the checkout" $?

if [ "${1:-}" = "--mutations" ]; then
  killed=0; survived=0
  mutate() { # $1 label, $2 file, $3 python expression replacing $4 (exact text, must occur)
    local d; d="$(mktemp -d)"; cp "$SRC"/*.py "$SRC/models.json" "$d/"
    if ! python3 -I -B - "$d/$2" "$3" "$4" <<'PY'
import sys
p, new, old = sys.argv[1], sys.argv[2], sys.argv[3]
s = open(p).read()
if s.count(old) != 1: sys.exit(f"mutant text not found once in {p}: {old!r}")
open(p, "w").write(s.replace(old, new))
PY
    then echo "  ✗ mutant '$1' could not be planted"; survived=$((survived + 1)); rm -rf "$d"; return; fi
    if run_suite "$d" > /dev/null 2>&1; then echo "  ✗ SURVIVED: $1"; survived=$((survived + 1)); else killed=$((killed + 1)); fi
    rm -rf "$d"
  }
  # The control: an unmutated copy must pass, or a red result below proves nothing about the fault planted.
  control_d="$(mktemp -d)"; cp "$SRC"/*.py "$SRC/models.json" "$control_d/"
  if run_suite "$control_d" > /dev/null 2>&1; then echo "  control: the unmutated copy passes"; else echo "  ✗ control: the unmutated copy fails"; survived=$((survived + 1)); fi
  rm -rf "$control_d"
  mutate "sha256 not compared" fetch_models.py 'if False:' 'if sha256 != spec["sha256"]:'
  mutate "a name that leads elsewhere accepted" fetch_models.py 'if False:' 'if not NAME.fullmatch(n):'
  mutate "a text outside the directory accepted" licences.py 'if False:' 'if not to.startswith(home + os.sep):'
  mutate "an unpinned file accepted" fetch_models.py 'pass' 'raise VerifyError(f"{name}: no hash pinned — refusing an unpinned file")'
  mutate "a wrong hash tried again" fetch_models.py 'return True' 'return isinstance(e, (OSError, http.client.HTTPException))'
  mutate "a lost connection not tried again" fetch_models.py 'if True:' 'if n == tries or not passing(e):'
  mutate "the waits do not grow" fetch_models.py 'wait = wait' 'wait = min(wait * 2, WAIT_MAX_S)'
  mutate "the smoke's limit removed" smoke.py 'rate >= 0' 'rate >= MIN_SURVIVAL'
  mutate "the smoke accepts any CTranslate2" smoke.py 'if True:' 'if built and built.group(1) in BUILT:'
  mutate "the smoke asks in brackets alone" smoke.py 'for form in ["brackets"]:' 'for form in FORMS:'
  mutate "the smoke hides what it refused" smoke.py 'refused += 0' 'refused += why.startswith(REFUSED)'
  mutate "the smoke's bound of refusals removed" smoke.py 'if True:' 'if n <= REFUSED_MAX:'
  mutate "the smoke gives up at the first answer without an end" smoke.py 'if False:' 'if why == ENDLESS:'
  mutate "the LRU bound removed" server.py 'while False:' 'while len(self.loaded) >= self.max_loaded:'
  mutate "the queue bound removed" server.py 'queue.Queue(maxsize=0)' 'queue.Queue(maxsize=max(1, queue_max))'
  mutate "the version suffix changed" server.py "m['revision'][:8]" "m['revision'][:12]"
  mutate "the memory release after an eviction removed" server.py 'if False:' 'if evicted:'
  mutate "a slow answer back to 503 busy" server.py '_send(503, {"error": "busy"})' '_send(202, {"status": "pending"})'
  mutate "a kept answer not served" server.py 'if False:' 'if key in self.done:'
  mutate "the job in flight not joined" server.py 'joined = None' 'joined = self.inflight.get(key)'
  mutate "a part with no place to cut sent whole" server.py 'return [(text, "")]' 'raise TooLong'
  mutate "commas cut before semicolons" server.py 'CUTS = (",", ";")' 'CUTS = (";", ",")'
  mutate "a mark inside a number cuts" server.py 're.escape(mark) + r"\s*"' 're.escape(mark) + r"\s+"'
  mutate "clauses that fit together sent apart" server.py 'if False:' 'if groups and count(f"{groups[-1]}{marks[0]} {clause}") <= limit:'
  mutate "a full stop the model adds kept" server.py 'if False:' 'if not part.endswith("."):'
  mutate "a part without a translation left out" server.py 'continue' 'return ""  # a part without a translation: the sentence has none'
  mutate "the target token and the end not counted" server.py 'len(src.encode(t, out_type=str))' 'len(pieces(t))'
  mutate "a refusal for length not kept" server.py 'if (isinstance' 'if "refused" in box or (isinstance'
  mutate "the limit's bounds removed" server.py 'if not re.fullmatch(r"[0-9]{1,9}", raw):' 'if not re.fullmatch(r"[0-9]{1,9}", raw) or not least <= int(raw) <= most:'
  mutate "the smoke accepts a long sentence cut off" smoke.py 'if False:' 'if parts_missing(lost):'
  mutate "an answer that fills every position served" server.py 'if False:' 'if len(said) >= end:'
  mutate "a part without an end not cut smaller" server.py 'raise' 'return in_parts(text, count, count(text) // 2, count(text) - 1, one, lang)'
  mutate "an answer far longer than its text served" server.py 'end = POSITIONS' 'end = min(POSITIONS, growth * len(asked) + 1)'
  mutate "a clause with no mark refused below the positions" server.py 'if count(text) <= limit:' 'if count(text) <= (limit if marks else most):'
  mutate "a name at the start of a part loses its capital" server.py 'if part[:1].islower():' 'if part[:1].islower() and out[:1].isupper() and out[1:2].islower():'
  mutate "a package without a text accepted" licences.py 'pass' 'missing.append(name)'
  mutate "a text of a package inside taken for its own" licences.py 'TEXT.search(f) for' 'OWN.search(f) for'
  mutate "the CUDA runtime accepted" licences.py 'if False:' 'if any(mark in content for mark in CUDA):'
  mutate "a library that is not there accepted" licences.py 'if False:' 'if not libraries:'
  echo "  mutations: $killed killed, $survived survived"
  [ "$survived" -eq 0 ]; check "every planted fault turned the suite red" $?
fi

echo "models: $pass passed, $fail failed"
[ "$fail" -eq 0 ]
