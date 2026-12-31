# Changelog

## [0.2.1](https://github.com/mavrovde/viafrei-translator/compare/v0.2.0...v0.2.1) (2026-12-31)


### Documentation

* place in the project group, guide to the documents, a check of links ([#23](https://github.com/mavrovde/viafrei-translator/issues/23)) ([6d72ced](https://github.com/mavrovde/viafrei-translator/commit/6d72ced5c8d4d5b106ed5a1138e0cae5db872895))


### Build and CI

* automatic updates take no machine from a release ([#25](https://github.com/mavrovde/viafrei-translator/issues/25)) ([b0a213c](https://github.com/mavrovde/viafrei-translator/commit/b0a213c914add39a0d3db56c5d801d7cbe7ab6f9))

## [0.2.0](https://github.com/mavrovde/viafrei-translator/compare/v0.1.0...v0.2.0) (2026-12-25)


### Added

* long sentences are translated in parts; an overlong or cut answer is no translation ([#19](https://github.com/mavrovde/viafrei-translator/issues/19)) ([0ac3b5d](https://github.com/mavrovde/viafrei-translator/commit/0ac3b5d1c8a70aedc77a6a67786772df09e02b6c))


### Build and CI

* a pull request counts for main alone ([#17](https://github.com/mavrovde/viafrei-translator/issues/17)) ([b29dda2](https://github.com/mavrovde/viafrei-translator/commit/b29dda23237dc6f772c162ad4ed614bd9aa33184))

## 0.1.0 (2026-12-24)


### Added

* adapt the moved code to a service of its own ([567354b](https://github.com/mavrovde/viafrei-translator/commit/567354bc4c9f02381e7975b06616553a336428af))
* move the model server, its models list and its tests ([a8f8f81](https://github.com/mavrovde/viafrei-translator/commit/a8f8f815332bff28d1fb5d96f5d714dbec99b3c3))
* the service around the moved code, and its image ([ae2a166](https://github.com/mavrovde/viafrei-translator/commit/ae2a166aaf5435cb9fc630f5bdefdfc3583de356))


### Fixed

* **models:** CTranslate2 without NVIDIA's parts ([#14](https://github.com/mavrovde/viafrei-translator/issues/14)) ([9b31ffa](https://github.com/mavrovde/viafrei-translator/commit/9b31ffa7d8c1444c52a974163ef94dd783499d23))
* **models:** the build tools take no path, and every model file is pinned by SHA-256 ([#9](https://github.com/mavrovde/viafrei-translator/issues/9)) ([791f741](https://github.com/mavrovde/viafrei-translator/commit/791f741433d7ffdc5d94bb865885f844e496d7dc))
* **models:** the check asks in the service's own forms, and a lost download is tried again ([#7](https://github.com/mavrovde/viafrei-translator/issues/7)) ([22806b5](https://github.com/mavrovde/viafrei-translator/commit/22806b59a4a66337c9598407eb8a2bbb415322a3))
* no models image is released while CTranslate2 holds NVIDIA's CUDA runtime ([4fcf70c](https://github.com/mavrovde/viafrei-translator/commit/4fcf70c9f80d294d67b7544ce0ec647c45fd832a))


### Documentation

* the contract, running, releasing, and the project's own papers ([33b767b](https://github.com/mavrovde/viafrei-translator/commit/33b767b7bd8c482ddf5a7b4d537ea45fc18a056f))


### Build and CI

* Bump googleapis/release-please-action from 5.0.2 to 5.0.3 ([#6](https://github.com/mavrovde/viafrei-translator/issues/6)) ([ea6ba9d](https://github.com/mavrovde/viafrei-translator/commit/ea6ba9d91df480949c6b91d483c4ed90ce40ebae))
* checks, the release of two private images, and what keeps it honest ([2c556ca](https://github.com/mavrovde/viafrei-translator/commit/2c556ca8e3928e830306633e1008c3145eb3966a))
* CTranslate2 from source, without NVIDIA parts ([#11](https://github.com/mavrovde/viafrei-translator/issues/11)) ([a99914e](https://github.com/mavrovde/viafrei-translator/commit/a99914e5145106d6fc19845a6b0b58ae02d34aed))
* public amd64 images, tested before one push ([#16](https://github.com/mavrovde/viafrei-translator/issues/16)) ([ad713c3](https://github.com/mavrovde/viafrei-translator/commit/ad713c36a9bf1a1b5f2160f1746f76a491b2d004))
* the first release is 0.1.0, and the models image stays on Python 3.11 ([#10](https://github.com/mavrovde/viafrei-translator/issues/10)) ([51f2648](https://github.com/mavrovde/viafrei-translator/commit/51f2648810cc527c90418e6194866a9ce6deb91f))
* the integration tests use viafrei-database 0.37.0 (schema 442) ([ff89593](https://github.com/mavrovde/viafrei-translator/commit/ff89593a302e1e8a2b4bdb5bb14e49219ec00862))
* the models image is built and smoked in seven parts side by side ([6eb7561](https://github.com/mavrovde/viafrei-translator/commit/6eb7561d8b932f4bd1cf414eb264df57c4751a77))
* the models image is smoked on arm64 too ([#15](https://github.com/mavrovde/viafrei-translator/issues/15)) ([dba69f3](https://github.com/mavrovde/viafrei-translator/commit/dba69f386531f95f0ab98ed53d4626354bdb82fd))

## Changelog

All notable changes of viafrei-translator. The versions follow [Semantic Versioning](https://semver.org); release-please writes the
entries from the commits.
