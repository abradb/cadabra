# Security Policy

## Supported versions

Security fixes are released for the latest version of cadabra only. Upgrade to the latest release to get them.

| Version | Supported |
| ------- | --------- |
| Latest release | Yes |
| Older releases | No |

## Verifying releases

Release archives and `checksums.txt` have GitHub artifact attestations from the release workflow, and the npm package has npm provenance. See [Verifying a download](README.md#verifying-a-download) for how to check them.

## Reporting a vulnerability

Please do not report security issues in public GitHub issues, discussions or pull requests.

Report them privately through GitHub instead: go to the [Security tab](https://github.com/abradb/cadabra/security) and click **Report a vulnerability**, or open [a new private report](https://github.com/abradb/cadabra/security/advisories/new) directly.

Please include:

- The cadabra version (`cadabra --version`) and the database and version you used
- A description of the issue and its impact
- Steps or a minimal `.cadabra` file to reproduce it

You'll get an acknowledgement as soon as possible. Once the issue is confirmed, a fix is released and a GitHub security advisory is published, crediting you unless you prefer otherwise.

## Scope and trust model

- `.cadabra` files are code. Column `default` values, column `computed` expressions, check `expr` values, index `where` predicates, view and materialized view queries (`as`), function and procedure bodies, argument types, argument defaults and result types, trigger `when` conditions and trigger bodies, and `native(...)` types are inserted into SQL as written, so review schema files from others before running `cadabra apply`, the same way you would review a migration. A function or procedure body runs with the privileges its `security` gives it whenever it is called, and a trigger's on every change to its table. On PostgreSQL, `cadabra plan` also sends check expressions and index predicates that differ from the database's to the server, to compare them: it adds them one statement at a time to an empty temporary copy of the table, in a transaction it rolls back, with a 5 second statement timeout and a 2 second lock timeout. The server evaluates the constant parts of an expression (immutable functions with constant arguments) when it does this. An expression whose parentheses don't balance, or that contains `;`, `--`, `/*` or `$` outside string literals, is not sent, and plan checks that each statement changed only the temporary table's one new constraint or index. In the same way, a declared view query that differs from the stored one is sent as `CREATE TEMP VIEW ... AS <query>`, one statement at a time with the extended protocol, in a transaction it rolls back, with the same timeouts and the same checks on the query, and plan checks that the statement added exactly one temporary relation, a view. Creating a view doesn't run its query, and PostgreSQL rejects a view whose `WITH` changes data. `cadabra inspect` on PostgreSQL renders the stored view queries the same way. Otherwise `plan` only reads the database's catalog (`information_schema` and `pg_catalog`), for example to find the views that use a column it would drop, or the objects that use an extension it would drop. On PostgreSQL it reads in a read-only transaction with a 5 second lock timeout: reading a view's definition takes a brief `ACCESS SHARE` lock on the tables and views it uses, so `plan` reads only the views of schemas where the files declare views, and fails rather than wait longer for a lock. On MySQL, `plan` never runs DDL: it compares view queries as text. Functions, procedures and triggers are never sent to the server by `plan` or `inspect`, on either database: creating a function can run its language's validator, and code in an untrusted language. `plan` compares what the catalog stores (the body as written, the argument and result types as the catalog writes them, and the attributes), reads them only in the schemas where the files declare them, and on PostgreSQL reads a trigger's `WHEN` condition with `pg_get_triggerdef`, which takes the same brief `ACCESS SHARE` lock on its table as reading a view's definition. A declared expression or body that gets `plan` to do more than that is a vulnerability, so please report it.
- On PostgreSQL, `apply` turns `check_function_bodies` off for its transaction while it creates functions and procedures, so they can come before the tables they use, and checks each SQL and PL/pgSQL body it created with the language's validator at the end of the same transaction, with `check_function_bodies` on whatever the role's default. A body that fails the check rolls back the whole apply. Bodies in other languages are not checked at apply: the validators of untrusted languages compile the body, which can run code, so they are checked when first called.
- On MySQL, replacing a view keeps its definer and SQL SECURITY, so that a replace doesn't change whose privileges its query runs with; a declared `sql_security` change is flagged in the plan. In the same way, a function, procedure or trigger that cadabra drops and creates again (MySQL can't replace them in place) keeps its definer, and a routine its SQL SECURITY unless it declares `security`; a declared `security` change is flagged. On PostgreSQL a `security` change is flagged too, and so is a `SECURITY DEFINER` routine created again, which the user cadabra connects as then owns. A plan that changes a view's, routine's or trigger's definer, owner or SQL SECURITY without saying so is a vulnerability, so please report it.
- `validate` and `plan` warn about a PostgreSQL `SECURITY DEFINER` function or procedure without a fixed `search_path` ending with `pg_temp`, through which a caller could make it use their own objects with its owner's privileges. cadabra doesn't manage privileges (`GRANT`): a routine dropped and created again loses those granted on it, and `plan` says so.
- Names (tables, columns, indexes, constraints, enums, views, sequences, extensions, functions, procedures, their arguments and settings, and triggers), trigger arguments, setting values and comments are escaped by cadabra. A name or comment that changes the generated SQL beyond the object it describes is a vulnerability, so please report it.
- Lint (in `plan`, `apply` and `validate --lint`) works only on the schema files, the schema `plan` already read and the plan's operations: it never runs anything on the database, not even `EXPLAIN`. A lint rule that gets cadabra to send anything more to the server is a vulnerability, so please report it. Naming rules' `pattern`s are Go regular expressions (RE2), which run in linear time, so a pattern in a schema file can't make lint hang. Lint is advice, not a security boundary: the `lint` block and `lint_ignore` blocks are in the schema files, so whoever can change those files can change what lint reports. In CI, pass `--lint-fail-on` from the workflow and have changes to lint settings reviewed.
- `cadabra visualize` draws names, types and enum values from the schema files or the database, which may come from someone else, for example in a pull request. It escapes them for each format (Mermaid, Graphviz DOT and SVG): a name that gets a diagram to run a script, load something, add a Mermaid directive, link or style, or change any other part of the diagram is a vulnerability, so please report it. `visualize` never changes a database: with `--from-db` or `--url` it reads the catalog as `plan` does, and `--diff` runs `plan`.
- `cadabra inspect` should never write credentials to its output. If it does, please report it.
