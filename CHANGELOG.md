# Changelog

## [2.1.2](https://github.com/skaphos/repokeeper/compare/v2.1.1...v2.1.2) (2026-12-12)


### Bug Fixes

* **ci:** put the OCI image version in the registry identifier ([#416](https://github.com/skaphos/repokeeper/issues/416)) ([03d74aa](https://github.com/skaphos/repokeeper/commit/03d74aa6ea6036b1a9d02bb52eb50ba396614ba8))
* **deps:** bump Go to 1.27.5 and update dependencies for the December 2026 security release ([#422](https://github.com/skaphos/repokeeper/issues/422)) ([169e76c](https://github.com/skaphos/repokeeper/commit/169e76cb07c461a6bad4957ace235f2d74c27200))

## [2.1.1](https://github.com/skaphos/repokeeper/compare/v2.1.0...v2.1.1) (2026-11-28)


### Bug Fixes

* **release:** label the container image with its MCP server name ([#413](https://github.com/skaphos/repokeeper/issues/413)) ([d014577](https://github.com/skaphos/repokeeper/commit/d014577a13657cda7b4c41948ecd3059a91e9f82))

## [2.1.0](https://github.com/skaphos/repokeeper/compare/v2.0.2...v2.1.0) (2026-11-28)


### Features

* **init:** add --ignored-paths and document ignoredPaths ([#409](https://github.com/skaphos/repokeeper/issues/409)) ([35c3227](https://github.com/skaphos/repokeeper/commit/35c32272d76da7a43ab86815babdf3971d7e680b))
* **mcp:** include registry checkouts in get_repo_metadata ([#411](https://github.com/skaphos/repokeeper/issues/411)) ([b05e6cb](https://github.com/skaphos/repokeeper/commit/b05e6cbf05d08927c2565b84e361398c2320cf62))
* **repometa:** warn on related_repos IDs missing from the registry ([#410](https://github.com/skaphos/repokeeper/issues/410)) ([b4d5c1b](https://github.com/skaphos/repokeeper/commit/b4d5c1b5e0a2668e28f0a733e57cc4fd3d943b24))


### Bug Fixes

* **config:** assign checkout IDs to a registry embedded in the config ([#412](https://github.com/skaphos/repokeeper/issues/412)) ([f55836b](https://github.com/skaphos/repokeeper/commit/f55836b9d9385ed04ef298f4c1e1c8d4187e3b9b))
* **deps:** bump Go to 1.27.4 and mcp-go to v1.6.0 to clear GO-2026-6859 and GO-2026-6911 ([ad1e877](https://github.com/skaphos/repokeeper/commit/ad1e8771bb56635d91280e4770f1bc39c4e3fa6c))
* **install:** stop damaging runtime configs and attempt every runtime ([#408](https://github.com/skaphos/repokeeper/issues/408)) ([f611a40](https://github.com/skaphos/repokeeper/commit/f611a40e4e31c100fd4daf03aa68eb76d3ad13c8))
* **release:** install mcp-publisher from its real package path ([ad1e877](https://github.com/skaphos/repokeeper/commit/ad1e8771bb56635d91280e4770f1bc39c4e3fa6c))

## [2.0.2](https://github.com/skaphos/repokeeper/compare/v2.0.1...v2.0.2) (2026-10-13)


### Bug Fixes

* **config:** find the nearest .repokeeper.yaml from subdirectories on Windows ([#380](https://github.com/skaphos/repokeeper/issues/380)) ([e9c306b](https://github.com/skaphos/repokeeper/commit/e9c306b7986b2b8adf4b30f2cbcbaf835d8c42e5))
* **export:** read branch data from real checkout paths ([#387](https://github.com/skaphos/repokeeper/issues/387)) ([d49747d](https://github.com/skaphos/repokeeper/commit/d49747d6801263b45933325e452fba83054a577b))
* **gitx:** preserve leading whitespace in git stdout so porcelain status parses correctly ([#384](https://github.com/skaphos/repokeeper/issues/384)) ([a0b2f18](https://github.com/skaphos/repokeeper/commit/a0b2f184f86b0a478737b85e856e84feac4c5a41))
* **index:** share one input reader across the questionnaire and confirmation ([#389](https://github.com/skaphos/repokeeper/issues/389)) ([38759ec](https://github.com/skaphos/repokeeper/commit/38759ec8a157ea9f13e66d39bf96b73a020f85ba))
* **mcp:** resolve labels and annotations per checkout ([#388](https://github.com/skaphos/repokeeper/issues/388)) ([f815d94](https://github.com/skaphos/repokeeper/commit/f815d94d0858a975e4e60c662e66b344cadd1984))
* **registry:** bind checkouts to registry entries by path across remote URL changes ([#386](https://github.com/skaphos/repokeeper/issues/386)) ([15c889c](https://github.com/skaphos/repokeeper/commit/15c889c5c6dff271f2fc1bc2f547f7fed5a7377f))
* **release:** drop deprecated cask postflight quarantine hook ([#385](https://github.com/skaphos/repokeeper/issues/385)) ([df4a804](https://github.com/skaphos/repokeeper/commit/df4a804148e652acd951bf0a893caa297d2f3754))
* **sync:** apply the per-repository timeout to sequential plan execution ([#383](https://github.com/skaphos/repokeeper/issues/383)) ([d7eb192](https://github.com/skaphos/repokeeper/commit/d7eb192e95fa7f4803c299ac95bcaa8a409f784d))
* **sync:** re-decide local updates after the plan's fetch ([#382](https://github.com/skaphos/repokeeper/issues/382)) ([60f645a](https://github.com/skaphos/repokeeper/commit/60f645a6ec9f5246c61c20e46d98d4140bed0387))

## [2.0.1](https://github.com/skaphos/repokeeper/compare/v2.0.0...v2.0.1) (2026-09-06)


### Bug Fixes

* **adapter:** restore read-only status and required MCP fields ([#356](https://github.com/skaphos/repokeeper/issues/356)) ([fb4bcbc](https://github.com/skaphos/repokeeper/commit/fb4bcbcf4c9dcee4377e38f12df72181970ea482)), closes [#353](https://github.com/skaphos/repokeeper/issues/353) [#354](https://github.com/skaphos/repokeeper/issues/354) [#355](https://github.com/skaphos/repokeeper/issues/355)

## [2.0.0](https://github.com/skaphos/repokeeper/compare/v1.4.0...v2.0.0) (2026-09-06)


### ⚠ BREAKING CHANGES

* **contract:** finish stable adapter JSON ([#351](https://github.com/skaphos/repokeeper/issues/351))
* **contract:** uniform adapter envelope and promotion to v1 (004) ([#348](https://github.com/skaphos/repokeeper/issues/348))
* retire the TUI (ADR-0017) ([#337](https://github.com/skaphos/repokeeper/issues/337))

### Features

* **contract:** uniform adapter envelope and promotion to v1 (004) ([#348](https://github.com/skaphos/repokeeper/issues/348)) ([997a4e6](https://github.com/skaphos/repokeeper/commit/997a4e66eb5239dbdaad786b0011fef4af3a46a7))
* retire the TUI (ADR-0017) ([#337](https://github.com/skaphos/repokeeper/issues/337)) ([5f43741](https://github.com/skaphos/repokeeper/commit/5f437412870b53d0300bc9b4045aa7ea551d99d6))


### Bug Fixes

* **cli:** resolve checkout selectors and surface repository errors ([#343](https://github.com/skaphos/repokeeper/issues/343)) ([e2e32b3](https://github.com/skaphos/repokeeper/commit/e2e32b38ddf0b3cc239f7c821836aa46ddd615ce))
* **contract:** finish stable adapter JSON ([#351](https://github.com/skaphos/repokeeper/issues/351)) ([038ee36](https://github.com/skaphos/repokeeper/commit/038ee36421e73e602223caf68b20f9f31042292b))
* **mcp:** align sync plans with CLI dry-run results ([#344](https://github.com/skaphos/repokeeper/issues/344)) ([04edfc3](https://github.com/skaphos/repokeeper/commit/04edfc31d40aeb1c1b71ab1bab613a5087e85490))
* **mcp:** keep registry state consistent ([#324](https://github.com/skaphos/repokeeper/issues/324)) ([43ab678](https://github.com/skaphos/repokeeper/commit/43ab67875bdce879e5052b5c8ccc3dd7f6579475)), closes [#318](https://github.com/skaphos/repokeeper/issues/318) [#319](https://github.com/skaphos/repokeeper/issues/319) [#320](https://github.com/skaphos/repokeeper/issues/320)
* **registry:** preserve missing checkout identities during scan ([#342](https://github.com/skaphos/repokeeper/issues/342)) ([7616687](https://github.com/skaphos/repokeeper/commit/7616687b79cbfd057db2fefe70296c3d373061a6))
* repair the two release qualification matrix failures ([#345](https://github.com/skaphos/repokeeper/issues/345)) ([7a4e281](https://github.com/skaphos/repokeeper/commit/7a4e2814cae1f0badff60944c71acae8fdee25a7))
* **security:** restrict import directory permissions ([#326](https://github.com/skaphos/repokeeper/issues/326)) ([45a9dc7](https://github.com/skaphos/repokeeper/commit/45a9dc7c1755262b60f68f386a49d10b3bdbfc6d))
* **test:** exclude integration-only packages from Ginkgo discovery ([#340](https://github.com/skaphos/repokeeper/issues/340)) ([29e9d60](https://github.com/skaphos/repokeeper/commit/29e9d60099e137fc8333afa7d3a39ef3bb492486))

## [1.4.0](https://github.com/skaphos/repokeeper/compare/v1.3.1...v1.4.0) (2026-07-26)


### Features

* **prune:** local branch prune-safety classification + retention policy (SKA-226, SKA-222) ([#274](https://github.com/skaphos/repokeeper/issues/274)) ([6a13964](https://github.com/skaphos/repokeeper/commit/6a13964891d3d02ef40d832c91762f915634ff83))
* **release:** conform to DECISIONS/0001 distribution channels ([#308](https://github.com/skaphos/repokeeper/issues/308)) ([8a0c75a](https://github.com/skaphos/repokeeper/commit/8a0c75ae7081f270b8ce4b73331acf16d026b0c8)), closes [#305](https://github.com/skaphos/repokeeper/issues/305)
* **status:** report stale remote-tracking refs ([#272](https://github.com/skaphos/repokeeper/issues/272)) ([0f22d7a](https://github.com/skaphos/repokeeper/commit/0f22d7a6397bcb99cf1e4b774a2766361182fd8d))

## [1.3.1](https://github.com/skaphos/repokeeper/compare/v1.3.0...v1.3.1) (2026-07-12)


### Bug Fixes

* **cli:** repair get reconcile flags, scan JSON, --only validation, and status display safety ([#263](https://github.com/skaphos/repokeeper/issues/263)) ([055e605](https://github.com/skaphos/repokeeper/commit/055e6054ffbbbc0bfa206016b9eba163ba1cf13e))
* **discovery:** fix symlink walking, root overlap, walk errors, bad excludes ([#264](https://github.com/skaphos/repokeeper/issues/264)) ([9e86cc6](https://github.com/skaphos/repokeeper/commit/9e86cc60e86d1561953214cadcc07f7a20445257))
* **engine:** structured sync plan steps + filter/adapter correctness ([#269](https://github.com/skaphos/repokeeper/issues/269)) ([cc954d3](https://github.com/skaphos/repokeeper/commit/cc954d3ff29e767613a525f922d7fa99b2ad4d84))
* **gitx:** harden git/hg exec boundary (stdout/stderr, locale, flag injection) ([#266](https://github.com/skaphos/repokeeper/issues/266)) ([004884e](https://github.com/skaphos/repokeeper/commit/004884e8b2274380d157c433d0c0614677eab59b))
* **mcp:** registry locking, mutation safety gates, and config-install data-loss fixes ([#267](https://github.com/skaphos/repokeeper/issues/267)) ([1fa5ba5](https://github.com/skaphos/repokeeper/commit/1fa5ba5ec1476da4bcba35e9ca3ab8109241987e))
* **persistence:** atomic writes, race-free registry lookups, and safer config/metadata loading ([#265](https://github.com/skaphos/repokeeper/issues/265)) ([b7f4daf](https://github.com/skaphos/repokeeper/commit/b7f4daf91e331d5a183e5b03164f1655ffe377d0))
* **tui:** program-reference race, unsynchronized registry writes, ghost rows, and 6 other TUI findings ([#270](https://github.com/skaphos/repokeeper/issues/270)) ([890c472](https://github.com/skaphos/repokeeper/commit/890c472fee329d154ce38a373fdde97a00cbabb4))

## [1.3.0](https://github.com/skaphos/repokeeper/compare/v1.2.0...v1.3.0) (2026-06-22)


### Features

* **index:** show unified diff of proposed vs existing repo metadata ([#248](https://github.com/skaphos/repokeeper/issues/248)) ([a708607](https://github.com/skaphos/repokeeper/commit/a708607c4650672107f05504b9c40635b6a247f7))

## [1.2.0](https://github.com/skaphos/repokeeper/compare/v1.1.0...v1.2.0) (2026-05-31)


### Features

* **get:** suggest repair-upstream for gone repos ([#237](https://github.com/skaphos/repokeeper/issues/237)) ([2c13aba](https://github.com/skaphos/repokeeper/commit/2c13abac79207c6d9a9e2b3c69b57bb9522a96bf))

## [0.7.1](https://github.com/skaphos/repokeeper/compare/v0.7.0...v0.7.1) (2026-04-18)


### Bug Fixes

* **release:** goreleaser owns release creation; postflight cask hook ([#194](https://github.com/skaphos/repokeeper/issues/194)) ([642f1a2](https://github.com/skaphos/repokeeper/commit/642f1a2cda37b7da99f51c07a3690016fd8025ac))

## [0.7.0](https://github.com/skaphos/repokeeper/compare/v0.6.1...v0.7.0) (2026-04-09)


### Features

* add repo-local metadata and bundled skill install workflows ([#51](https://github.com/skaphos/repokeeper/issues/51)) ([71ed6a6](https://github.com/skaphos/repokeeper/commit/71ed6a64b2d7859ae23c9087d90770f7e94dca1d))
* **ci:** add main-branch CI summary and coverage artifact ([#12](https://github.com/skaphos/repokeeper/issues/12)) ([b3fe501](https://github.com/skaphos/repokeeper/commit/b3fe50120b68f1036883f812602f1581085cd8d5))
* **cli:** add -o and wide output for status and sync ([b39b46b](https://github.com/skaphos/repokeeper/commit/b39b46b38b0cc28b299adc8e29f55103545e68c6))
* **cli:** add kubectl-style describe repo subcommand ([e3f8f21](https://github.com/skaphos/repokeeper/commit/e3f8f21f8126455a4e051b76fcfbad81dac2a212))
* **cli:** add kubectl-style get/reconcile/repair aliases ([40893ff](https://github.com/skaphos/repokeeper/commit/40893ffdf75804d24a4736f202ebdbc8be65dd17))
* **cli:** add no-headers flag for table outputs ([590dca0](https://github.com/skaphos/repokeeper/commit/590dca05404bc06675558b4b8684fe5b44b75194))
* **cli:** add phase-1 field-selector filtering ([4c1eec8](https://github.com/skaphos/repokeeper/commit/4c1eec8384b041ca8dca7c31aeb6da0001533395))
* **cli:** enforce mutating confirmations and diverged guidance ([25cf228](https://github.com/skaphos/repokeeper/commit/25cf22876481078317a1ce2d10170254c4da7ec9))
* **cli:** gate color output to tty table streams ([1c2a7e5](https://github.com/skaphos/repokeeper/commit/1c2a7e5862a31d4039f76042a2fcc8f4a689bb5e))
* **cli:** make get and reconcile direct commands ([7054843](https://github.com/skaphos/repokeeper/commit/7054843d34663214d38dcee9ced6756c046bcbfd))
* **config:** add apiVersion and kind to schema ([1c1a0a2](https://github.com/skaphos/repokeeper/commit/1c1a0a2b8ec2ab2f3eaa735e3291efc07299f0f8))
* **config:** treat missing gvk as v1alpha1 and migrate on save ([b5a8674](https://github.com/skaphos/repokeeper/commit/b5a86741ee4c38b9873609acc66f0b0754c8f455))
* **delete:** add tracking-only ignore path workflow ([85600a2](https://github.com/skaphos/repokeeper/commit/85600a21c809e056350a96e3a8110c9710bad32e))
* **describe:** add top-level repo describe command ([ae4599f](https://github.com/skaphos/repokeeper/commit/ae4599f1c6151c40262ec95a1ff5f1930643805e))
* **edit:** add per-repo upstream update command ([f2b4b65](https://github.com/skaphos/repokeeper/commit/f2b4b657051d4ba6f5b21f5e443ad1585fac1f02))
* **edit:** open single repo entry in system editor ([7bcde53](https://github.com/skaphos/repokeeper/commit/7bcde53ecb939122ae57ef92e3722e880b91e5a2))
* **import:** accept bundle path arg or stdin ([313d400](https://github.com/skaphos/repokeeper/commit/313d400ab120704ee4104632d10e30b0b0a38616))
* **import:** allow merge-mode clone for selected entries ([9de16ac](https://github.com/skaphos/repokeeper/commit/9de16ac5a697db95b2d15728505fcf50afff909a))
* **import:** default to merge mode with conflict policy ([d72dd13](https://github.com/skaphos/repokeeper/commit/d72dd132afe30263168c6970a52bb4e970b5ce37))
* **import:** improve bundle preflight and TUI metadata editing ([b37cbd6](https://github.com/skaphos/repokeeper/commit/b37cbd61366227a70fb6148d5ffb1e7529e66bbe))
* **import:** preserve checked-out branch across export ([da7d8a5](https://github.com/skaphos/repokeeper/commit/da7d8a51a0fac5ca4ff945fa3c2c12c2f664c1d6))
* **import:** skip missing and no-upstream repos; inline progress dots ([ac7a395](https://github.com/skaphos/repokeeper/commit/ac7a3950dd58e0f88c523ced393aa2080fde6d73))
* **import:** stream progress, confirm once, and continue clone errors ([68c7670](https://github.com/skaphos/repokeeper/commit/68c76709d7259e06ab96f162e253a83bbfd9184c))
* **index:** add explicit label promotion workflows ([#61](https://github.com/skaphos/repokeeper/issues/61)) ([22ecace](https://github.com/skaphos/repokeeper/commit/22ecace99fb4c99376524891037114d2e64e5ca3))
* **label:** add kubectl-style label command for repos ([88fac77](https://github.com/skaphos/repokeeper/commit/88fac776bb0b92e76a1d9ac2b1a01cf3e5d632c5))
* **m7:** add custom-columns output selector ([db62b42](https://github.com/skaphos/repokeeper/commit/db62b42efadcba0783975df887829e464f73e47c))
* **m7:** add deterministic tiny-width column compaction ([0197efd](https://github.com/skaphos/repokeeper/commit/0197efd54c6b4bc898b3ab74ae6142db0e5bfc3e))
* **m7:** add width-aware table truncation for tty output ([fddf907](https://github.com/skaphos/repokeeper/commit/fddf907aeb161449629a411524dc2539f1599e64))
* **m7:** add wrap support across table views ([c5b5803](https://github.com/skaphos/repokeeper/commit/c5b5803441bde31b7cc62b1eb068922eecfeda83))
* **m7:** switch table rendering to liggitt/tabwriter ([bd33eca](https://github.com/skaphos/repokeeper/commit/bd33eca1aed019f25c080ab437767001f673e5a8))
* **m8:** add experimental multi-vcs adapter selection ([c45d3c5](https://github.com/skaphos/repokeeper/commit/c45d3c520d0f1f13030be4c29f66eb2a303877da))
* **m8:** close feedback loop items and sync hg action labels ([ededcfb](https://github.com/skaphos/repokeeper/commit/ededcfb9a19bd2da8f5f45a4912c6231eabbd997))
* **m8:** harden hg sync capability handling ([97d59e4](https://github.com/skaphos/repokeeper/commit/97d59e4b20aad745bb3610b9f7fa3b201ef98c5b))
* **m8:** remove bazaar vcs support ([56ce2cb](https://github.com/skaphos/repokeeper/commit/56ce2cb47b4186a4ee7d630323f0844a01e44e1e))
* **metadata:** add labels annotations and selector filtering ([d220a0b](https://github.com/skaphos/repokeeper/commit/d220a0b5fa51cee69ca071d8c3ac15a653cfb5c6))
* **move:** relocate tracked repos with rollback-safe registry updates ([4c8c076](https://github.com/skaphos/repokeeper/commit/4c8c0763700b35718b78852aa0f4c59825c1126a))
* **portability:** add file-only import and checkout-missing sync ([84831de](https://github.com/skaphos/repokeeper/commit/84831de280933743e57408e72b25ee17eca762bc))
* **portability:** preserve import layout and default export to stdout ([dda026b](https://github.com/skaphos/repokeeper/commit/dda026b2e85b0ba13d613dae058a039af0b0da6c))
* **quality:** add perf benchmark tracking and coverage reporting ([7c29000](https://github.com/skaphos/repokeeper/commit/7c29000578b11ba2e706695deb7c4979efa9a2ea))
* **reconcile:** heartbeat dots with colored streamed outcomes ([552c34c](https://github.com/skaphos/repokeeper/commit/552c34c20ee052356de871150d190b3b0057eef8))
* **reconcile:** stream row output as repos complete ([0232b95](https://github.com/skaphos/repokeeper/commit/0232b95b97c836d10ffe35a89359f8a5e17078e5))
* **registry:** support checkout-aware repo identity ([c79b798](https://github.com/skaphos/repokeeper/commit/c79b798a82d1a79665c03c1b4e73cd6272d8a9ad))
* **release:** publish to skaphos/homebrew-tools tap ([#11](https://github.com/skaphos/repokeeper/issues/11)) ([332c0d7](https://github.com/skaphos/repokeeper/commit/332c0d7047ddcdc3a22245e70d56c31531a651a5))
* **repair-upstream:** resolve target branch per repo with autodetect ([6d3286a](https://github.com/skaphos/repokeeper/commit/6d3286a27dfcbf49aae2efc598a28a7761a42be6))
* **repo:** add add/delete commands and mirror registry tracking ([ead9de7](https://github.com/skaphos/repokeeper/commit/ead9de7b5c456af90e5530bc164968165d6ec7e5))
* **scan,delete:** mark absent repos and confirm destructive delete ([84c932b](https://github.com/skaphos/repokeeper/commit/84c932bb435c77d9a5d9cf2fb46cebeb5c5a1f0e))
* **scan:** add no-headers support for table output ([0c26140](https://github.com/skaphos/repokeeper/commit/0c261408451519e72f6a82ca2ca0584f0bec14da))
* **status:** add diverged filter for reporting and sync ([5b7bc1a](https://github.com/skaphos/repokeeper/commit/5b7bc1a30960ff8650681356aeb58c5a2b8e7e85))
* **status:** add explicit remote-mismatch reconcile modes ([c112f64](https://github.com/skaphos/repokeeper/commit/c112f64fcea22385aa81423e3bef52f102f5df19))
* **status:** add remote-mismatch filtering ([66e241a](https://github.com/skaphos/repokeeper/commit/66e241a05e5fa206262b5e62d257ce80d568b7c6))
* **status:** add repair-upstream command ([39ee932](https://github.com/skaphos/repokeeper/commit/39ee932150ab93a76e9e7b5cb26d61c0493ea89c))
* **sync:** add optional push for ahead local branches ([1447ff0](https://github.com/skaphos/repokeeper/commit/1447ff0c84754ea8868c420eaa56e175e4045858))
* **sync:** add preflight plan and confirmation prompt ([3be1cff](https://github.com/skaphos/repokeeper/commit/3be1cfffcc5a8ef0834699e9b2d3494febf24ec2))
* **sync:** add protected-branch rebase safeguards ([9a8011b](https://github.com/skaphos/repokeeper/commit/9a8011b8bb5ed3eb33c62c3294da1a8a748441c8))
* **sync:** add stable outcome categories for automation ([4f5c109](https://github.com/skaphos/repokeeper/commit/4f5c10968427c739acc5057047d86dcaae76de25))
* **sync:** align table output with status columns ([dbd99f2](https://github.com/skaphos/repokeeper/commit/dbd99f28f6e0dbef81bb6af0915a889e5dd16095))
* **sync:** default protected branches to explicit opt-in ([3a5936e](https://github.com/skaphos/repokeeper/commit/3a5936e2b1f0efdc5b346cdd21ed04c071f6ec18))
* **sync:** make tracked main branch configurable ([b4150a6](https://github.com/skaphos/repokeeper/commit/b4150a660daacb8cc1d9196a4399faf799312690))
* **sync:** prefetch and gate local rebase updates ([7040a6a](https://github.com/skaphos/repokeeper/commit/7040a6a79accc4fa5a3f24f7818890741bc0d912))
* **sync:** summarize failed repo actions deterministically ([285c681](https://github.com/skaphos/repokeeper/commit/285c681624966722e89a6f4339510caf7523b216))
* **sync:** support fail-fast mode via continue-on-error ([321a8c1](https://github.com/skaphos/repokeeper/commit/321a8c1c2a8a4c3b9649f82a651c667aa4a04d69))
* **sync:** update current tracking branch, not just main ([200d6c6](https://github.com/skaphos/repokeeper/commit/200d6c60e52bda496be07eca6a3fd3defb4ca42b))


### Bug Fixes

* **build:** stop ignoring cmd package sources ([b2aeabd](https://github.com/skaphos/repokeeper/commit/b2aeabd5cca1b3adc37085abdcebf980e985c1f9))
* **ci:** fall back to github token for release-please ([a733f64](https://github.com/skaphos/repokeeper/commit/a733f649ebc78b321176f6759dfb1750432fea1f))
* **ci:** Get release-please to sign off on its commits to appease dco ([#181](https://github.com/skaphos/repokeeper/issues/181)) ([941d90c](https://github.com/skaphos/repokeeper/commit/941d90cdf841c310ea9a6184ba4a3febce1bf764))
* **ci:** harden summary step and add config test debug ([8eeaea7](https://github.com/skaphos/repokeeper/commit/8eeaea7e47e3ddd0f923aefd4e67829e68805131))
* **ci:** resolve adapter test compile break and document svu commit triggers ([8e3d9cf](https://github.com/skaphos/repokeeper/commit/8e3d9cf1af289ef4d6e2bba198806658ce9e2deb))
* **ci:** resolve all static analysis and race detector violations ([1f03c82](https://github.com/skaphos/repokeeper/commit/1f03c82aec4c3af9bfbe5a3e2ae3ec723c18d98f))
* **ci:** resolve reuse metadata and stabilize macOS config test ([7e663d4](https://github.com/skaphos/repokeeper/commit/7e663d430c9e9aa1addcb044ce716b31846dbd40))
* **ci:** upgrade golangci-lint action to v8 ([6267fad](https://github.com/skaphos/repokeeper/commit/6267fade824b22ee5d396cdc6421e5e0a658aa8b))
* **cli:** propagate critical output write and flush errors ([459a5a7](https://github.com/skaphos/repokeeper/commit/459a5a75ba9d070edbb0fef5f8ac9ad675a88883))
* **cli:** treat output write failures as non-fatal debug events ([f639607](https://github.com/skaphos/repokeeper/commit/f639607c55d33be99abce311fb9558c44ed6e325))
* **describe:** enforce root-bounded path selector normalization ([e106fd7](https://github.com/skaphos/repokeeper/commit/e106fd7b71905a16d0a721edec171ff9b2116a8c))
* **discovery,status,sync:** permission skip, exit codes, streaming, tracking color ([5184b6f](https://github.com/skaphos/repokeeper/commit/5184b6fab08928556cc70021057038f97fc84471))
* **edit:** validate upstream format before applying ([49ebd0d](https://github.com/skaphos/repokeeper/commit/49ebd0d9832e364b1a1e14512dee8502eedf5a15))
* **engine,sync,vcs:** correct goroutine deadlock, --yes flag, and error chain ([315a8ff](https://github.com/skaphos/repokeeper/commit/315a8ff2dad2e3506d3d0dad30f3b4270ba64db2))
* **engine:** synchronize registry mutations during sync flows ([b6d170f](https://github.com/skaphos/repokeeper/commit/b6d170fa25e42091e3fd6ebb55e01c1e3e3c0bb3))
* **import:** default to local .repokeeper.yaml path ([9fae2d8](https://github.com/skaphos/repokeeper/commit/9fae2d88bdd0856ad629656f65a3b0fd2be6c94a))
* **import:** mark clone failures as missing ([8feee7a](https://github.com/skaphos/repokeeper/commit/8feee7ae4edd18450dccebf3d930f8dd0c41ab91))
* **import:** preserve upstream-missing metadata flow ([f1b39f2](https://github.com/skaphos/repokeeper/commit/f1b39f20b3e9c9f84748a7a20adc80854c36f9ff))
* **import:** report target conflicts instead of requiring empty dir ([b4d3855](https://github.com/skaphos/repokeeper/commit/b4d38555c5d1d43c9e94bc6da85c5fcee5c17e9c))
* **import:** skip local bundle entries without remote URLs ([22f9ef8](https://github.com/skaphos/repokeeper/commit/22f9ef8f9f57b61395e29565117b921bcc7bbccd))
* **init,export:** replace config on reinit and sanitize portable paths ([06be2b8](https://github.com/skaphos/repokeeper/commit/06be2b80d5c3f0bd09c44792a09ce5b54de6ef5d))
* **init:** align config behavior with user expectations ([9ddea17](https://github.com/skaphos/repokeeper/commit/9ddea17fc315adb9f3db2b424b703a0c288dd0bd))
* **mcp,selector:** address PR follow-up bugs ([#176](https://github.com/skaphos/repokeeper/issues/176)) ([e06e58d](https://github.com/skaphos/repokeeper/commit/e06e58d88c09f256cece157be59e4e6272a9f51b))
* **mcp:** tighten tool input contracts ([#177](https://github.com/skaphos/repokeeper/issues/177)) ([e8c8f34](https://github.com/skaphos/repokeeper/commit/e8c8f345ec5691b77a32a546facd44a0126c8cf4))
* **mcp:** wrap list structured content responses ([#180](https://github.com/skaphos/repokeeper/issues/180)) ([375b77a](https://github.com/skaphos/repokeeper/commit/375b77ad9598ffbf8e164273e72714cc07fba770))
* **portability:** harden editor parsing and cross-platform path matching ([158c009](https://github.com/skaphos/repokeeper/commit/158c009ed611b6dd6eafce777cf1a4a90e5777b3))
* **portability:** preserve import paths and normalize export payload ([832530b](https://github.com/skaphos/repokeeper/commit/832530b87dc0d12fbbd2d4c11cda07f006d2990d))
* **scripts:** restore executable bit after SPDX update ([ff989b6](https://github.com/skaphos/repokeeper/commit/ff989b6e95b944988ed1058183b4b7de37b2f714))
* **status:** align colored table output and stabilize status formatting ([087d34d](https://github.com/skaphos/repokeeper/commit/087d34dfab9e039ae9d5c4c6f3c88741c7c4c7f2))
* **sync:** improve skipped update reason messages ([1848210](https://github.com/skaphos/repokeeper/commit/1848210916e691d4f2ef6f9c0c668fe5dc5f6256))
* **sync:** normalize fetch failures with stable error constants ([794670b](https://github.com/skaphos/repokeeper/commit/794670b3bb6903bbf3154401a7aad792eca9da2b))
* **sync:** suppress already-up-to-date local-update skip label ([c9b6190](https://github.com/skaphos/repokeeper/commit/c9b6190fd720d676fa28393b83e0d95252f87912))
* **test:** normalize macOS symlinked temp paths ([dd565f2](https://github.com/skaphos/repokeeper/commit/dd565f246252c8d35e231390adb0b7143ee390f3))
* **tools:** upgrade OpenTelemetry SDK to v1.43.0 for PATH hijack fix ([10e3031](https://github.com/skaphos/repokeeper/commit/10e3031084ca5af9445b919a341ebda05ed19b1c))
* **windows:** normalize import paths and test editor handling ([704544f](https://github.com/skaphos/repokeeper/commit/704544f1f9da76d75f2a908c8bedde10ad4e69f7))


### Performance Improvements

* **sync:** avoid extra status pass for table output ([c11d8a5](https://github.com/skaphos/repokeeper/commit/c11d8a5cf8d6b366d9877d364eb79f98bb52e97b))
* **sync:** parallelize planned execution and honor runtime flags ([ba6e8c8](https://github.com/skaphos/repokeeper/commit/ba6e8c8b872b69182f7d84599c6e462c1006bccb))

## [0.6.1](https://github.com/skaphos/repokeeper/compare/v0.6.0...v0.6.1) (2026-04-03)


### Bug Fixes

* **ci:** fall back to github token for release-please ([988a8e8](https://github.com/skaphos/repokeeper/commit/988a8e84f739313c5cb453d288189c08bbe9f422))
* **ci:** Get release-please to sign off on its commits to appease dco ([#181](https://github.com/skaphos/repokeeper/issues/181)) ([cdec1b7](https://github.com/skaphos/repokeeper/commit/cdec1b720cece7128d83ea6e503c82a8f9518dba))
* **mcp:** tighten tool input contracts ([#177](https://github.com/skaphos/repokeeper/issues/177)) ([0522162](https://github.com/skaphos/repokeeper/commit/05221629b65d1f96a553a9914737b997cc9495b9))
* **mcp:** wrap list structured content responses ([#180](https://github.com/skaphos/repokeeper/issues/180)) ([6c62994](https://github.com/skaphos/repokeeper/commit/6c62994d844f82eae97e1dff454bb36c3c6c4d3a))
