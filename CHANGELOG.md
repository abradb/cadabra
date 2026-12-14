# Changelog

## [0.10.0](https://github.com/abradb/cadabra/compare/v0.9.0...v0.10.0) (2026-12-14)


### Features

* add visualize command for ER diagrams of the schema ([a5c1a42](https://github.com/abradb/cadabra/commit/a5c1a4245c0566a395ea21ce31c1082b004b5f70))


### Bug Fixes

* filter MySQL diagrams by the database name ([4efabb6](https://github.com/abradb/cadabra/commit/4efabb66677948d13859f8902d13b96011173142))
* give the clean ID to the lower-case name when names differ in case ([6b407b9](https://github.com/abradb/cadabra/commit/6b407b921b8386924df184ab7628338c2ca551ef))
* refuse to write a diagram over the schema files ([a2d20cf](https://github.com/abradb/cadabra/commit/a2d20cfa306d805fb6a013aea0aaac5859b90792))
* show the connected MySQL database by its name in diagram IDs ([06e844e](https://github.com/abradb/cadabra/commit/06e844edd27e6e9db0eb39ee53980e3657839924))
* warn when visualize finds no tables in the database ([a8ac58c](https://github.com/abradb/cadabra/commit/a8ac58c520733bd5522337444cdb34dc1e242122))

## [0.9.0](https://github.com/abradb/cadabra/compare/v0.8.0...v0.9.0) (2026-12-07)


### Features

* lint planned changes and the declared schema ([249791d](https://github.com/abradb/cadabra/commit/249791d5a023589cc305cd465019b8b6d5a106f6))
* report MySQL primary key drops that copy the table ([063c449](https://github.com/abradb/cadabra/commit/063c449feb8e165ec07806b13e183b48ce771d09))


### Bug Fixes

* build INVALID PostgreSQL indexes again ([887f837](https://github.com/abradb/cadabra/commit/887f8371c8a8926708b34e0a881f6ec95a581557))
* escape control characters in lint output ([8205dc5](https://github.com/abradb/cadabra/commit/8205dc54f9658e0cf67b60a00a8212a8461c72e2))
* report a foreign key a column change leaves without an index ([49b488e](https://github.com/abradb/cadabra/commit/49b488eae9bf147e2ebfd0560bfddf4c665fce5a))
* report MySQL computed expression changes as table copies ([50524d9](https://github.com/abradb/cadabra/commit/50524d9042dbb67260203722fcddb0a3e05db505))
* report timestamp to timestamptz changes as table rewrites ([cd12305](https://github.com/abradb/cadabra/commit/cd12305756eeecf0bc371fac503665c4164445bb))

## [0.8.0](https://github.com/abradb/cadabra/compare/v0.7.0...v0.8.0) (2026-12-07)


### Features

* manage functions ([bde3cc1](https://github.com/abradb/cadabra/commit/bde3cc17c8fa17907e1ad40672f9ee718ce5e395))
* manage stored procedures ([91dd61f](https://github.com/abradb/cadabra/commit/91dd61fa1410daf417ac5b3c8d96ae467d13c00a))
* manage triggers ([f07d457](https://github.com/abradb/cadabra/commit/f07d45717c40579e214b7793a67288ca7abbdad7))
* read functions, procedures and triggers in convert ([6075892](https://github.com/abradb/cadabra/commit/607589222c9423d3078e1038a3438fa1821c51d3))


### Bug Fixes

* check created function bodies even when the default is off ([c6a60b4](https://github.com/abradb/cadabra/commit/c6a60b4e3660822755baaf5108433a2768c2a47d))
* create routines that use a table row type before the views ([caf689d](https://github.com/abradb/cadabra/commit/caf689dc45e30df6663377e7e3dde0545b40034a))
* flag a security definer function replaced by a new signature ([accc0b9](https://github.com/abradb/cadabra/commit/accc0b9203faaa6764f71d5324fa46867384e1da))
* ignore the partition copies of a trigger when dropping its function ([f5b8e36](https://github.com/abradb/cadabra/commit/f5b8e363bb7a58f07d1dd8b7e98d98db4ae73bbc))
* keep a set returning function with out arguments returning a set ([a651e12](https://github.com/abradb/cadabra/commit/a651e12f044467a4e4a926b2ed56a939a9e6c595))
* read back a trigger function whose name has a dot ([edeedce](https://github.com/abradb/cadabra/commit/edeedce9b2f57b7a3e0f2a2acd33cbcf76c4a1a7))
* refuse to drop and create again a view with undeclared triggers ([2e0885c](https://github.com/abradb/cadabra/commit/2e0885c9f261a20b8d5d0bdd37b9c969f230b55f))
* warn when the plan account can not read a MySQL routine body ([d781237](https://github.com/abradb/cadabra/commit/d7812377d1417f5018bfae9537aaffb87da0d02e))

## [0.7.0](https://github.com/abradb/cadabra/compare/v0.6.0...v0.7.0) (2026-12-07)


### Features

* manage materialized views on PostgreSQL ([c7071d2](https://github.com/abradb/cadabra/commit/c7071d2429b048ef17a50d7b6ee6f89c5afec84b))
* manage PostgreSQL extensions ([64d80e8](https://github.com/abradb/cadabra/commit/64d80e8450de1556ee261921a6eec31d6bf19ab2))
* manage sequences on PostgreSQL ([772e3a9](https://github.com/abradb/cadabra/commit/772e3a916dc4f18ef88513ec21c25bb9f28dae16))
* manage views ([b8532ed](https://github.com/abradb/cadabra/commit/b8532ed056479aaf7497b9168f898420ebb7b076))


### Bug Fixes

* compare more MySQL view queries as MySQL stores them ([3782e34](https://github.com/abradb/cadabra/commit/3782e349b9ba706d6a4bcce99ee2db6b740b305b))
* keep a MySQL view definer and SQL SECURITY when replacing it ([7020c54](https://github.com/abradb/cadabra/commit/7020c54b6eff7405c787d2ff33bbed83180a4f33))
* read a serial sequence that other defaults share as a sequence ([d4e8e6e](https://github.com/abradb/cadabra/commit/d4e8e6e94b23187346004a4716b00ed72a896514))
* read view definitions only where views are declared, with a lock timeout ([f74d26e](https://github.com/abradb/cadabra/commit/f74d26e7e942b26f499487528476b830250364d9))
* refuse a plan that drops a view a declared view still uses ([4f16ba4](https://github.com/abradb/cadabra/commit/4f16ba4ba70c6b88370f1d8dd01223b9c7106839))
* refuse an unknown sequence type when generating SQL ([8a36740](https://github.com/abradb/cadabra/commit/8a36740179bddfd6d354efaf19a62b037c8056fb))
* warn when convert skips part of a view in a MySQL versioned comment ([3f3d3f7](https://github.com/abradb/cadabra/commit/3f3d3f704876567e08cebc5ab1715adf09b65fcb))

## [0.6.0](https://github.com/abradb/cadabra/compare/v0.5.0...v0.6.0) (2026-12-06)


### Features

* add MySQL table charset and collation ([2a8aee1](https://github.com/abradb/cadabra/commit/2a8aee18da5903ed39f93faddea17110ec400b36))


### Bug Fixes

* compare ANSI_QUOTES names on MySQL as names in backticks ([600415c](https://github.com/abradb/cadabra/commit/600415cbcc06b04b11ebcb8ce52690c872492d5e))
* keep a column character set when its table default changes ([2793315](https://github.com/abradb/cadabra/commit/27933154dd26650c857329cf08df359da7a19859))
* keep an older state file when its names cannot be read ([2f6dbc8](https://github.com/abradb/cadabra/commit/2f6dbc81b0e9a7ce91a7a69d6b0886832ad0171a))
* keep database names from changing connection error hints ([00b95fa](https://github.com/abradb/cadabra/commit/00b95fa92c3ec20c586c721548d443923dc133f2))
* name the views that block a column rebuild at plan time ([e607faf](https://github.com/abradb/cadabra/commit/e607faf92935c6e92af12d537d5903ce0e7a2883))
* name the views that use a table a plan drops ([2262dd7](https://github.com/abradb/cadabra/commit/2262dd726ae468a8a6dfc1ebb77b9b993a7e863f))
* read double quotes in expressions as each database does ([6d236d4](https://github.com/abradb/cadabra/commit/6d236d44a054787be1e1635a109da68d322d7749))
* read MySQL strings as NO_BACKSLASH_ESCAPES does ([6ac0d3d](https://github.com/abradb/cadabra/commit/6ac0d3de5982dd687e5df580f6d1d0a12367e134))
* read PostgreSQL escape strings when finding columns in a check ([7457c95](https://github.com/abradb/cadabra/commit/7457c958420e96a935354368a6a87d8b8dd9f575))
* record MySQL collations in the state file ([bf72cc4](https://github.com/abradb/cadabra/commit/bf72cc4c4a45b01175db55419a33b1f696bd5015))
* report a change cadabra cannot make before the views it affects ([7d7f431](https://github.com/abradb/cadabra/commit/7d7f4319813940b116a9f69d25d94351577959a1))
* say a MySQL user may not use the database on error 1044 ([0a18310](https://github.com/abradb/cadabra/commit/0a183105df29fc8e7469a64cb8373c9f916cacea))
* upgrade an older state file on an apply with no changes ([0464d1c](https://github.com/abradb/cadabra/commit/0464d1cef96a1e7cb71847c41f5fc1dbfceca965))

## [0.5.0](https://github.com/abradb/cadabra/compare/v0.4.0...v0.5.0) (2026-12-06)


### ⚠ BREAKING CHANGES

* computed columns that older inspect output wrote as plain columns are now planned to stop being computed, flagged and with a warning, and the schemas of enum blocks are now read, so tables and enums found there that are not declared are planned to be dropped. Review the first plan after upgrading.

### Features

* add computed columns ([92c5934](https://github.com/abradb/cadabra/commit/92c59343cdf278e5e3f09329cb768c5f4dd1d131))
* add MySQL on_update, charset and collation column attributes ([ef9acc8](https://github.com/abradb/cadabra/commit/ef9acc8b3e0156ad9961cb8a5c23673b8c130210))
* create missing schemas and databases before creating objects in them ([1176476](https://github.com/abradb/cadabra/commit/1176476478b9a79a31d6be0feca561672460dfd8))
* support enums in non-public PostgreSQL schemas ([a660b49](https://github.com/abradb/cadabra/commit/a660b49a77c8cde6609a98198e3115f6b075acd5))


### Bug Fixes

* convert mysqldump output so that it plans no changes ([92a8227](https://github.com/abradb/cadabra/commit/92a822792fee72179636c36b7e146139fef1aa09))
* flag computed columns that become plain columns ([c84ab59](https://github.com/abradb/cadabra/commit/c84ab5978c114fb3412a17d1a866200c0f704dd3))
* flag MySQL collation changes as able to change data ([49473df](https://github.com/abradb/cadabra/commit/49473df802f516adbe52aa02a1ea4b8e213fe400))
* keep column constraints written after an inline foreign key in convert ([53d7057](https://github.com/abradb/cadabra/commit/53d7057fa2643f9b397fa367c65be8368755da52))
* leave an undeclared MySQL ON UPDATE alone ([d3d0bc2](https://github.com/abradb/cadabra/commit/d3d0bc22ea50b6802ba93bb2b0cf4258a5bf62a3))
* leave undeclared MySQL character sets and collations alone ([77527ed](https://github.com/abradb/cadabra/commit/77527ed9b84c313a6da67f43c471cf7d5a5473cc))
* read enum defaults written by older inspect output ([87b53cd](https://github.com/abradb/cadabra/commit/87b53cd0bd1a2bc9bd71e9e34f7dc2fcf1607353))
* record constraint names in the state file ([71ea411](https://github.com/abradb/cadabra/commit/71ea411de0b22115342e283286e5ad08dfa512e5))
* reject a MySQL index that repeats a foreign key index ([c2acc67](https://github.com/abradb/cadabra/commit/c2acc67c8f3b3505561b9306769aa7baf1f005e9))
* reject MySQL foreign keys on virtual computed columns ([ca38a16](https://github.com/abradb/cadabra/commit/ca38a169b589436dac53d14656ec36a9c26caf16))
* show why the plan flags a column change ([316e0a2](https://github.com/abradb/cadabra/commit/316e0a2d93a2846a5d552c597bcc685c11b5585f))
* treat quoted names as names when comparing expressions ([b90ea0e](https://github.com/abradb/cadabra/commit/b90ea0e1e1d710498f430b207f2e403cf2bd15ff))


### Documentation

* add notes on upgrading to 0.5 ([22776e6](https://github.com/abradb/cadabra/commit/22776e6fda6c2f1cd20ca04b22dd7db929387093))

## [0.4.0](https://github.com/abradb/cadabra/compare/v0.3.0...v0.4.0) (2026-12-06)


### ⚠ BREAKING CHANGES

* on MySQL, a table schema other than public now names a separate database that cadabra reads and changes, and cadabra needs privileges on it.

### Features

* align attributes in the files inspect and convert write ([8d3c91a](https://github.com/abradb/cadabra/commit/8d3c91a4de556fbf75b00328b3979dac51cbdcf2))
* make --verbose show the database and each statement apply runs ([36a13b0](https://github.com/abradb/cadabra/commit/36a13b0b265def57c3f55fa83ac771799eac80ed))
* support enum blocks on MySQL as ENUM column types ([d06c58a](https://github.com/abradb/cadabra/commit/d06c58a6b6a8e5f64b7b3830e15d20f64f9f3b32))


### Bug Fixes

* convert pg_dump output faithfully ([6fbddc9](https://github.com/abradb/cadabra/commit/6fbddc906b43fcd58f28ba84a4cb8850cc5e3a96))
* convert values when PostgreSQL has no cast for a type change ([990a103](https://github.com/abradb/cadabra/commit/990a10384b7f9f5b12e4c3b57241102af7a91c48))
* flag destructive changes and stop silently planning against the state file ([b43cead](https://github.com/abradb/cadabra/commit/b43ceadc7b203d89e3ac55b8e27ab5062021e9c9))
* keep MySQL check expressions intact when reading them back ([ad3d8be](https://github.com/abradb/cadabra/commit/ad3d8bea154d00b450202ce949fe25416988d3d0))
* let a PostgreSQL apply use an enum value it adds ([6660b87](https://github.com/abradb/cadabra/commit/6660b871fbe0d1eb1c81115423343b90ee6c013b))
* point parse errors at the file and line and suggest fixes ([49f7713](https://github.com/abradb/cadabra/commit/49f7713aada595eba9f0ef37af5a866cb1473131))
* print each CLI error once and show usage only for usage errors ([216bfcf](https://github.com/abradb/cadabra/commit/216bfcf23e9d13cfe8bec37246cd07385de615cd))
* read and change every MySQL database a schema names ([3ef0e50](https://github.com/abradb/cadabra/commit/3ef0e50b0a74d08326c5d24e636c92d226c481c8))
* rebuild foreign keys that reference a unique key being replaced ([03a9c7c](https://github.com/abradb/cadabra/commit/03a9c7c4328db4f4e1aa44242e9eefe4ab68c670))
* refuse PostgreSQL type changes whose conversion can change data ([6ff33e0](https://github.com/abradb/cadabra/commit/6ff33e04ad1e62d2f73d0d652519039db8b77bc6))
* report which statements ran when a MySQL apply fails ([81e88f3](https://github.com/abradb/cadabra/commit/81e88f3f60b49b1e1f2710d7ef61da9c87777f3b))
* say a MySQL statement may have run when the connection drops ([134251d](https://github.com/abradb/cadabra/commit/134251da0b95552226376d3634c4686cb0402cd3))
* say what was tried and what to check when a connection fails ([b7eef31](https://github.com/abradb/cadabra/commit/b7eef3188f4a405afee01b61419797b8e1e61033))
* stop expression comparison from hiding casts and literal changes ([4e256b5](https://github.com/abradb/cadabra/commit/4e256b5c18746248b50e283c9a37492a167d5956))
* stop flagging type changes that keep every value as destructive ([4165889](https://github.com/abradb/cadabra/commit/4165889a0f5b1a607d3d37ea657028a26d96e73f))


### Documentation

* explain that a MySQL schema other than public is another database ([65e2083](https://github.com/abradb/cadabra/commit/65e20831153c811569843397925b769eff24400d))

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
