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

- `.cadabra` files are code. Column `default` values, column `computed` expressions, check `expr` values, index `where` predicates and `native(...)` types are inserted into SQL as written, so review schema files from others before running `cadabra apply`, the same way you would review a migration. On PostgreSQL, `cadabra plan` also sends check expressions and index predicates that differ from the database's to the server, to compare them: it adds them one statement at a time to an empty temporary copy of the table, in a transaction it rolls back, with a 5 second statement timeout and a 2 second lock timeout. The server evaluates the constant parts of an expression (immutable functions with constant arguments) when it does this. An expression whose parentheses don't balance, or that contains `;`, `--`, `/*` or `$` outside string literals, is not sent, and plan checks that each statement changed only the temporary table's one new constraint or index. Otherwise `plan` only reads the database's catalog (`information_schema` and `pg_catalog`), for example to find the views that use a column it would drop. A declared expression that gets `plan` to do more than that is a vulnerability, so please report it.
- Names (tables, columns, indexes, constraints, enums) and comments are escaped by cadabra. A name or comment that changes the generated SQL beyond the object it describes is a vulnerability, so please report it.
- `cadabra inspect` should never write credentials to its output. If it does, please report it.
