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

- `.cadabra` files are code. Column `default` values, column `computed` expressions, check `expr` values, index `where` predicates, view and materialized view queries (`as`) and `native(...)` types are inserted into SQL as written, so review schema files from others before running `cadabra apply`, the same way you would review a migration. On PostgreSQL, `cadabra plan` also sends check expressions and index predicates that differ from the database's to the server, to compare them: it adds them one statement at a time to an empty temporary copy of the table, in a transaction it rolls back, with a 5 second statement timeout and a 2 second lock timeout. The server evaluates the constant parts of an expression (immutable functions with constant arguments) when it does this. An expression whose parentheses don't balance, or that contains `;`, `--`, `/*` or `$` outside string literals, is not sent, and plan checks that each statement changed only the temporary table's one new constraint or index. In the same way, a declared view query that differs from the stored one is sent as `CREATE TEMP VIEW ... AS <query>`, one statement at a time with the extended protocol, in a transaction it rolls back, with the same timeouts and the same checks on the query, and plan checks that the statement added exactly one temporary relation, a view. Creating a view doesn't run its query, and PostgreSQL rejects a view whose `WITH` changes data. `cadabra inspect` on PostgreSQL renders the stored view queries the same way. Otherwise `plan` only reads the database's catalog (`information_schema` and `pg_catalog`), for example to find the views that use a column it would drop, or the objects that use an extension it would drop. On PostgreSQL it reads in a read-only transaction with a 5 second lock timeout: reading a view's definition takes a brief `ACCESS SHARE` lock on the tables and views it uses, so `plan` reads only the views of schemas where the files declare views, and fails rather than wait longer for a lock. On MySQL, `plan` never runs DDL: it compares view queries as text. A declared expression that gets `plan` to do more than that is a vulnerability, so please report it.
- On MySQL, replacing a view keeps its definer and SQL SECURITY, so that a replace doesn't change whose privileges its query runs with; a declared `sql_security` change is flagged in the plan. A plan that changes a view's definer or SQL SECURITY without saying so is a vulnerability, so please report it.
- Names (tables, columns, indexes, constraints, enums, views, sequences, extensions) and comments are escaped by cadabra. A name or comment that changes the generated SQL beyond the object it describes is a vulnerability, so please report it.
- `cadabra inspect` should never write credentials to its output. If it does, please report it.
