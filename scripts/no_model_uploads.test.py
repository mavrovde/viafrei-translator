"""Tests of no_model_uploads.py: every way out for a model, planted in a workflow
that is as it should be. scripts/models.test.sh runs them."""

from __future__ import annotations

import os
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import no_model_uploads as guard  # noqa: E402

HEAD = "env:\n  DOCKER_BUILD_RECORD_UPLOAD: false\n\njobs:\n  a:\n    steps:\n"
GOOD = """      - uses: actions/checkout@1
      - uses: actions/upload-artifact@1 # v1
        with:
          name: x
          path: |
            compared/*.json
            compared/*.sha256
          retention-days: 7
      - uses: docker/build-push-action@1
        with:
          context: ctranslate2
          cache-to: type=gha,scope=x
      - name: build
        run: docker buildx build --target converted --output type=local,dest=converted models
"""
MODELS = "ghcr.io/mavrovde/viafrei-translator-models"


def build(name: str, more: str = "") -> str:
    return ("      - uses: docker/build-push-action@1\n        with:\n          context: models\n"
            f"          outputs: type=image,name={name},push-by-digest=true,name-canonical=true,push=true\n{more}")


def job(image: str, step: str, matrix: str = "") -> str:
    return f"  b:\n{matrix}    env:\n      IMAGE: {image}\n    steps:\n{step}"


def upload(path: str) -> str:
    return f"      - uses: actions/upload-artifact@1\n        with:\n          path: {path}\n"


class Uploads(unittest.TestCase):
    def test_what_may_be_uploaded_may(self) -> None:
        self.assertEqual(guard.faults(HEAD + GOOD), [])
        for path in ("wheel/*.whl", "digest/*.digest", "total/total.json", '"report-${{ matrix.part }}.md"'):
            self.assertEqual(guard.faults(HEAD + GOOD + upload(path)), [], path)

    def test_every_way_out_for_a_model_is_a_fault(self) -> None:
        ways = {
            "a directory": upload("part"),
            "the converted models": upload("converted/**"),
            "everything": upload("."),
            "a model": upload("converted/opus-mt-de-en/model.bin"),
            "an archive": upload("models.tar.zst"),
            "one bad path among good ones": upload("|\n            a.json\n            converted"),
            "no path": "      - uses: actions/upload-artifact@1\n        with:\n          name: x\n",
            "the cache": "      - uses: actions/cache@1\n        with:\n          path: converted\n",
            "saving the cache": "      - uses: actions/cache/save@1\n        with:\n          path: a.json\n",
            "a page": "      - uses: actions/upload-pages-artifact@1\n        with:\n          path: a.json\n",
            "somebody's action": "      - uses: someone/action-gh-release@1\n        with:\n          files: converted\n",
            "the build cache of the models": "      - uses: docker/build-push-action@1\n        with:\n          context: models\n          cache-to: type=gha\n",
            "the build cache by hand": "      - run: docker buildx build --cache-to type=gha models\n",
            "a release": "      - run: gh release upload v1 converted.tar\n",
            "a new release": "      - run: |\n          gh release create x converted.tar\n",
            "a wheel release with more": "      - run: |\n          " + sorted(guard.RELEASED)[1] + " converted.tar\n",
            "by hand": "      - run: curl --data-binary @model.bin https://uploads.github.com/x\n",
        }
        for name, step in ways.items():
            self.assertTrue(guard.faults(HEAD + GOOD + step), name)

    def test_images_go_to_the_private_packages(self) -> None:
        by_env = build("${{ env.IMAGE }}")
        two = "    strategy:\n      matrix:\n        include:\n          - image: viafrei-translator-service\n            context: .\n          - image: %s\n"
        by_matrix = "ghcr.io/mavrovde/${{ matrix.image }}"
        for good in (build(MODELS), job(MODELS, by_env), job(by_matrix, by_env, two % "viafrei-translator-models")):
            self.assertEqual(guard.faults(HEAD + GOOD + good), [], good)
        ways = {
            "another package": build("ghcr.io/mavrovde/other"),
            "a longer name": build(MODELS + "-public"),
            "another package by env": job("ghcr.io/mavrovde/other", by_env),
            "one bad name of a matrix": job(by_matrix, by_env, two % "other"),
            "a name nobody set": build("${{ env.IMAGE }}"),
            "a name of an input": build("${{ inputs.image }}"),
            "a name set in a step": job(MODELS, '      - run: echo "IMAGE=ghcr.io/x/y" >> "$GITHUB_ENV"\n' + by_env),
            "a second output": build(MODELS).replace("outputs: ", "outputs: |\n            type=registry,name=x\n            "),
            "two names": build(f'"{MODELS},ghcr.io/x/y"'),
            "push with tags": "      - uses: docker/build-push-action@1\n        with:\n          context: models\n          push: true\n          tags: ghcr.io/x/y\n",
            "push by an expression": "      - uses: docker/build-push-action@1\n        with:\n          context: .\n          push: ${{ x }}\n",
            "docker push": "      - run: docker push ghcr.io/x/y\n",
            "docker push to the private one": f"      - run: docker push {MODELS}:x\n",
            "docker image push": "      - run: |\n          docker image push ghcr.io/x/y\n",
            "over two lines": "      - run: |\n          docker \\\n            push ghcr.io/x/y\n",
            "buildx --push": "      - run: docker buildx build --push -t ghcr.io/x/y models\n",
            "buildx --output": "      - run: docker buildx build -o type=registry,name=ghcr.io/x/y models\n",
            "a copy": f"      - run: docker buildx imagetools create -t ghcr.io/x/y {MODELS}@sha256:1\n",
            "the tags of a release without their list": f"      - run: |\n          {guard.TAGS}\n",
            "another tool": f"      - run: crane copy {MODELS} ghcr.io/x/y\n",
            "a local action": "      - uses: ./.github/actions/push\n",
            "a quoted local action": '      - uses: "./.github/actions/push"\n',
            "an action from an image": "      - uses: docker://ghcr.io/x/y\n",
            "a named step with a local action": "      - name: x\n        uses: ./push\n",
            "a reusable workflow": "  b:\n    uses: ./.github/workflows/push.yml\n",
            "somebody's workflow": "  b:\n    uses: x/y/.github/workflows/push.yml@1\n",
            "a step on one line": "      - { uses: ./push }\n",
        }
        for name, more in ways.items():
            self.assertTrue(guard.faults(HEAD + GOOD + more), name)

    def test_the_tags_of_a_release(self) -> None:
        head = HEAD.replace("env:\n", "env:\n  REGISTRY: ghcr.io/mavrovde\n")
        step = "      - run: |\n" + "".join(f"          {x}\n" for x in (*guard.TAGS_FOR, guard.TAGS))
        self.assertEqual(guard.faults(head + GOOD + step), [])
        for old, new in (("viafrei-translator-models;", "other;"), ('image="$REGISTRY/$name"', 'image="ghcr.io/x/$name"'), ('-t "$image:$t"', '-t "x:$t"')):
            self.assertTrue(guard.faults(head + GOOD + step.replace(old, new)), new)
        self.assertTrue(guard.faults(head.replace("mavrovde", "x") + GOOD + step))
        self.assertTrue(guard.faults(head + GOOD + step.replace(guard.TAGS, "image=x\n          " + guard.TAGS)))

    def test_a_step_that_cannot_be_read_is_a_fault(self) -> None:
        odd = "        - uses: actions/upload-artifact@1\n          with:\n            path: converted\n"
        self.assertTrue(guard.faults("env:\n  DOCKER_BUILD_RECORD_UPLOAD: false\njobs:\n  a:\n    steps:\n" + odd))

    def test_a_comment_is_no_step(self) -> None:
        self.assertEqual(guard.faults(HEAD + GOOD + "      # - uses: actions/upload-artifact@1 with a path\n"), [])

    def test_the_record_of_a_build_is_off(self) -> None:
        self.assertEqual(len(guard.faults("jobs:\n  a:\n    steps:\n" + GOOD)), 1)


if __name__ == "__main__":
    unittest.main()
