# Changelog

## [0.3.0](https://github.com/abradb/cadabra/compare/v0.2.0...v0.3.0) (2026-12-06)


### Features

* add a where attribute for partial indexes on PostgreSQL ([08f52fb](https://github.com/abradb/cadabra/commit/08f52fb2a61487b9b4c3e806bd35c9c50f2a9766))
* add ref_schema for foreign keys that reference another schema ([6eef370](https://github.com/abradb/cadabra/commit/6eef370e5168090ed9768ac84d86daed1d9ce6e5))
* add table-level primary_key for composite keys in any column order ([329eba2](https://github.com/abradb/cadabra/commit/329eba285d47be2ec45949ba0a5e5563354bcea5))
* support generated = "by_default" as AUTO_INCREMENT on MySQL ([d2e888c](https://github.com/abradb/cadabra/commit/d2e888ce239cc384ca22cd67289dca65e9e0f594))


### Bug Fixes

* ask PostgreSQL whether a differently written expression is the same ([3582cb9](https://github.com/abradb/cadabra/commit/3582cb9439ac5a1bbae302acc0afdf904fe4db3b))
* change MySQL keys around AUTO_INCREMENT columns in one statement ([8410aa9](https://github.com/abradb/cadabra/commit/8410aa9f6314ef184c3e231e45acf75e2a4c4ca5))
* compare check expressions and index predicates ignoring formatting ([9f5789a](https://github.com/abradb/cadabra/commit/9f5789affa0b0bd339811d5862353f8043388452))
* diff primary keys and apply primary key changes ([f1aaf47](https://github.com/abradb/cadabra/commit/f1aaf47cac353a248a2afb9161db7cf6faca5523))
* drop enums after the tables and columns that use them ([163db89](https://github.com/abradb/cadabra/commit/163db89b82dba4d9362d22c907db655b2a31c5a0))
* drop MySQL indexes and primary keys that a foreign key uses ([f1aa5d4](https://github.com/abradb/cadabra/commit/f1aa5d4abd4e85777665e59312b3e4861ebdd1f7))
* inspect PostgreSQL arrays, extension and other non-generic types correctly ([f430d2e](https://github.com/abradb/cadabra/commit/f430d2e57671e616f31d4ee9a22b212a176d0d08))
* keep declared expressions from reaching beyond their clause during plan ([8cbe1e6](https://github.com/abradb/cadabra/commit/8cbe1e66c559652c4d7fee3c6cbbead2a9092f1c))
* keep enums in the state file and count enum and check changes in the plan summary ([c4ed68f](https://github.com/abradb/cadabra/commit/c4ed68f299d7bd5e012ce26595eb27e334a92258))
* leave indexes cadabra can't represent alone instead of misreading them ([0fd2c1a](https://github.com/abradb/cadabra/commit/0fd2c1a0bd3074e12c343631039d541350100960))
* limit the server work plan can cause when comparing expressions ([f6b5a95](https://github.com/abradb/cadabra/commit/f6b5a95b5d5a1660c2dfcaad0eb152eb23d38e83))
* make plans converge for unique, identity, enum and comment changes ([3e004fe](https://github.com/abradb/cadabra/commit/3e004fe90456037de4f87588a24e40ecaad40450))
* match check constraints the way PostgreSQL and MySQL report them ([aeb0e70](https://github.com/abradb/cadabra/commit/aeb0e70a3e985cc7ae597476052710601a7c529b))
* read PostgreSQL foreign keys from pg_constraint ([7e73d2d](https://github.com/abradb/cadabra/commit/7e73d2d097066e3b39cf5ad343cd08050c94e94f))
* reject foreign keys that don't reference a unique key ([65d1430](https://github.com/abradb/cadabra/commit/65d1430b028d7689c6b183cafd9a80fb299dff34))
* reject MySQL AUTO_INCREMENT columns that don't start a key ([e0fa164](https://github.com/abradb/cadabra/commit/e0fa164c0c4e3de9855f9aea0c8cc0e971341410))
* show every changed column attribute in plan output ([dbaef09](https://github.com/abradb/cadabra/commit/dbaef0950942241b0468a0b713880f66c600b14c))
* stop planning changes for uuid, jsonb, timestamptz and bytea columns on MySQL ([f1b350b](https://github.com/abradb/cadabra/commit/f1b350b4e1a441e9ad3263873b5a30b9a61cd542))
* stop replanning a MySQL unique index named after its only column ([ba0db97](https://github.com/abradb/cadabra/commit/ba0db97db4d081b905721a7752753d49e89ba6ec))
* tell users which ref_schema to add for a foreign key to another schema ([40a4526](https://github.com/abradb/cadabra/commit/40a4526bbdf9ba376f2f0743b3738c7ff2386f09))
* treat on_delete and on_update = "no action" as the default ([a601e15](https://github.com/abradb/cadabra/commit/a601e15c061788dd641d4c6a0a27e0d5f7d87049))
* validate schemas in plan and apply, not only in validate ([7af6d05](https://github.com/abradb/cadabra/commit/7af6d05cd25a73c3f86836c0ccfb486db5c9ad3f))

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
