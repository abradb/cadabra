# Changelog

## [0.2.0](https://github.com/abradb/cadabra/compare/v0.1.5...v0.2.0) (2026-12-06)


### Features

* support TLS certificate verification and use TLS for MySQL when available ([d3d5049](https://github.com/abradb/cadabra/commit/d3d5049d49ea0a1a64b13cbbfadcc32603101a63))

## [0.1.5](https://github.com/abradb/cadabra/compare/v0.1.4...v0.1.5) (2026-12-06)


### Bug Fixes

* escape credentials when building database connection strings ([06a3a99](https://github.com/abradb/cadabra/commit/06a3a990cce65b635db7d87d025e87539aceac06))
* escape identifiers and string literals in generated SQL ([1a8170e](https://github.com/abradb/cadabra/commit/1a8170eceeb5c53a6226e6acc99c2149548ea81e))
* escape strings written by inspect and convert as HCL literals ([d304bd9](https://github.com/abradb/cadabra/commit/d304bd91092e64b72f73bfffb20ecdacf49998b1))
* never write the database password in inspect output ([2853cff](https://github.com/abradb/cadabra/commit/2853cff42ec0926e6e4e82ae9bac86246a3dc2a2))
* read PostgreSQL index columns from the catalog ([a917610](https://github.com/abradb/cadabra/commit/a917610ac9716f215351368eb7545af46ae2deaa))

## [0.1.4](https://github.com/abradb/cadabra/compare/v0.1.3...v0.1.4) (2026-12-05)


### Bug Fixes

* **npm:** download the binary on first run if install scripts were skipped ([f1d1840](https://github.com/abradb/cadabra/commit/f1d1840f7333df9240a8c638c3f37276dc6f7313))
* **npm:** install a working cadabra command ([d008faf](https://github.com/abradb/cadabra/commit/d008faff547244ef06dadd2f1897fb458c691cb2))

## [0.1.3](https://github.com/abradb/cadabra/compare/v0.1.2...v0.1.3) (2026-12-05)


### Bug Fixes

* **examples:** give the advanced users table a primary key ([56b4959](https://github.com/abradb/cadabra/commit/56b4959daf0cb7a69726447e319bef284597ef0f))
* make plan converge after apply on PostgreSQL and MySQL ([afa2b7b](https://github.com/abradb/cadabra/commit/afa2b7b9a66b67640c3ead3cbc5744167b7b3247))

## [0.1.2](https://github.com/abradb/cadabra/compare/v0.1.1...v0.1.2) (2026-04-20)


### Bug Fixes

* enable automated publish pipeline ([4a18c42](https://github.com/abradb/cadabra/commit/4a18c422cd292960160894f2d18f5f4e959a914d))

## [0.1.1](https://github.com/abradb/cadabra/compare/v0.1.0...v0.1.1) (2026-04-20)


### Bug Fixes

* use scoped npm package name ([fc00a5a](https://github.com/abradb/cadabra/commit/fc00a5a23f8258e7979155405f5699a20e7116f1))
