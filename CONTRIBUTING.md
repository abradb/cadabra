# Contributing to Cadabra

Thanks for your interest in contributing to cadabra.

## Getting Started

You need Go 1.22 or newer. Docker is only needed for the integration tests.

```bash
git clone https://github.com/abradb/cadabra.git
cd cadabra
go mod tidy
go build -o cadabra .
go test ./...
```

## Commit Messages

We use [Conventional Commits](https://www.conventionalcommits.org/) to auto-generate changelogs and version bumps.

| Prefix   | Meaning         | Version bump           |
| -------- | --------------- | ---------------------- |
| `feat!:` | Breaking change | Major (0.1.0 to 1.0.0) |
| `feat:`  | New feature     | Minor (0.1.0 to 0.2.0) |
| `fix:`   | Bug fix         | Patch (0.1.0 to 0.1.1) |
| `docs:`  | Documentation   | None                   |
| `test:`  | Tests           | None                   |
| `ci:`    | CI workflows    | None                   |
| `chore:` | Maintenance     | None                   |

## Pull Requests

1. Fork the repo
2. Create a branch: `feat/your-feature` or `fix/your-fix`
3. Make your changes
4. Run tests: `go test ./...` (and `make db-up test-integration` if you touched a provider, the planner or the diff engine)
5. Run lint: `go vet ./...`
6. Commit with a conventional commit message
7. Open a PR against `main`

Keep PRs focused. One feature or fix per PR.

## Project Structure

```
cmd/          CLI commands (cobra)
lang/         HCL parser, type system, writer, SQL converter
schema/       Data model, diff engine, operations
provider/     Database provider interface and implementations
state/        State backends (live introspection, JSON file)
planner/      Plan orchestration and terminal formatter
lint/         Lint rules for a plan's changes and the declared schema
visualize/    ER diagrams of a schema: Mermaid, Graphviz DOT and SVG
examples/     Example .cadabra files
integration/  Integration tests against real databases (build tag `integration`)
npm/          npm package: a launcher plus an installer that downloads the release binary
docker-compose.yml  Test databases for the integration tests
```

## Adding a New Database Provider

1. Create `provider/yourdb/` with these files:
   - `provider.go` to implement the `Provider` interface and register via `init()`. Set the `transactional_ddl` capability in `Metadata()` only if the database can roll back schema changes, and have `Execute` call its progress function before each statement and return a `*provider.ExecError` for the statement that failed, so `apply --verbose` can show each statement and `apply` can report which statements ran
   - `types.go` for generic to provider type mappings
   - `introspect.go` to query `information_schema` or equivalent
   - `sqlgen.go` to generate DDL for each operation type
2. If the database stores several declarations the same way (as MySQL stores `uuid` as `CHAR(36)`), implement `provider.SchemaNormalizer` so they compare equal after introspection. Reject features the database doesn't support in `schema/validate.go`, rather than generating no SQL
3. Add tests in `provider/yourdb/sqlgen_test.go`
4. Import the provider in `planner/planner.go` and `cmd/inspect.go`
5. Add the database to `docker-compose.yml`, add `integration/yourdb_test.go` (mirror `postgres_test.go`), and add its supported versions to the `integration` matrix in `.github/workflows/test.yml`

## Adding a New Schema Object

1. Add the struct to `schema/model.go` (or a file of its own, as `schema/view.go`, `schema/sequence.go` and `schema/extension.go` do) and a field for it to `Schema`
2. Add operation types to `schema/operations.go`, with a priority that orders them around the objects they use, and a case in `Describe`
3. Add diff logic to `schema/diff.go`. Decide which objects of the new kind cadabra manages: an object the files don't declare must be dropped only where the files declare one of its kind (see `diffViews` and `diffSequences`), so files written before the new kind existed plan no drops. Add an upgrade integration test for it. If the object lives in a schema, add the schema to `collectSchemaNames` in `planner/planner.go` and to `createSchemas`. If reading the object can wait for locks or needs privileges, have `plan` read it only in the schemas where the files declare it, as `provider.ViewScope` and `provider.RoutineScope` do
4. Add HCL block parsing to `lang/parser.go`
5. Add HCL output to `lang/writer.go`
6. Add SQL generation to both `provider/postgres/sqlgen.go` and `provider/mysql/sqlgen.go`
7. Add introspection to both `provider/postgres/introspect.go` and `provider/mysql/introspect.go`. If the database reports the object in a different form than it was declared (casts, quoting, parentheses), normalize it (see `schema/normalize.go`)
8. Add plan formatting to `planner/formatter.go`, a count to `PlanSummary`, and, if dropping or changing it can lose data, a case in `planner/destructive.go`. Record it in the state file (`state/file.go`), and read it in `lang/sqlparse.go` for `convert`
9. Add checks for the new object to `schema/validate.go` (references to columns or tables that don't exist, invalid values, databases that don't support it)
10. Add unit tests, and extend the integration tests so that applying a schema with the new object and planning again shows no changes, and `inspect` keeps the object

Every operation must generate SQL: `GenerateSQL` fails on one that produces none, because it would stay in every later plan. Escape every name with `quoteIdent` (PostgreSQL) or `backtick` (MySQL) and every literal with `quoteLiteral` or `quoteString`, and write values in `lang/writer.go` with `hclString`. `plan` must stay read-only: catalog queries only, apart from the guarded rendering in `provider/postgres/render.go`. Compare code objects (functions, procedures, triggers) with what the catalog stores, never by creating them, and when two forms can't be shown to be the same, plan the change with a warning that says why. Step 7 is easy to miss. Without introspection, cadabra can create the object but can't see it afterwards, so every later `plan` tries to create it again.

## Adding a Lint Rule

Lint rules live in `lint/`. A rule about a plan's changes (locks, rewrites, lost data) goes in `lint/rules_plan.go` and looks at the operations; a rule about the declared schema (missing indexes, naming) goes in `lint/rules_schema.go` and looks at the declared tables.

1. Add the rule to `Rules` in `lint/lint.go`: its ID (`category/name`, never renamed once released), default severity, database (`"postgres"`, `"mysql"` or `""` for both), whether it needs a plan, a one-line summary, and any settings with their defaults and checks. New rules that are a matter of taste default to `off`.
2. Report findings with `c.report`. Start a finding about an operation with `c.opFinding`, which names the object and collects its `lint_ignore` blocks; a finding about the declared schema lists the objects it is about in `touches` (see `touchedBy`), so that `plan` reports it only when the plan creates or changes one of them. Give every finding a message that says what happens and a fix that says what to do instead.
3. Be right for every supported database version, and prefer reporting nothing to a false alarm: when what you know (the declared and current schemas) can't tell, don't report it, and list the case in the README.
4. Lint must never touch a database: it gets the schemas and operations `plan` already has, and must not import a provider or run SQL. `TestImports` checks its imports.
5. Add unit tests to `lint/lint_test.go`, a row to the rule table in the README's [Rules](README.md#rules) section (`TestRulesDocumented` checks it), and for a rule about locks, a case to the integration tests in `integration/lint_test.go`, which check the rules against what each database version really does.

## Tests

Run all tests:

```bash
go test ./...
```

Run a specific package:

```bash
go test ./schema -v
```

Run a specific test:

```bash
go test ./schema -run TestDiff_AddColumn -v
```

### Integration tests

Integration tests run `plan` → `apply` → `plan` and `inspect` round-trips against real PostgreSQL and MySQL. They need Docker and are behind the `integration` build tag, so `go test ./...` skips them.

```bash
make db-up              # generates test TLS certificates, then docker compose up -d --wait (Postgres 19 on :5432, MySQL 26 on :3306)
make test-integration   # go test -tags integration ./integration/...
make db-down
```

Each test creates and drops its own database. CI runs the same compose file.

Name each integration test after the database it needs: `TestPostgres_...` or `TestMySQL_...`. CI starts one database per job and selects its tests with `-run '^TestPostgres_'` or `-run '^TestMySQL_'`, so a test named otherwise never runs in CI, and a test can't use both databases. To run one database's tests locally, as CI does:

```bash
go test -tags integration ./integration/... -run '^TestMySQL_' -count=1
```

`make db-up` first runs `go run ./integration/gencerts`, which writes a throwaway CA and a `localhost` server certificate to `integration/.certs/` (gitignored). Both databases start with TLS so the tests can check every `sslmode`. If you start the databases with `docker compose up` directly, run that command first or the TLS tests will fail.

The databases default to the latest PostgreSQL and MySQL. CI also tests every supported version: PostgreSQL 15–19 and MySQL 8.4, 9.7 and 26. To reproduce a specific one, set `POSTGRES_VERSION` or `MYSQL_VERSION`:

```bash
POSTGRES_VERSION=15 MYSQL_VERSION=8.4 make db-up test-integration
```

If ports 5432 or 3306 are already in use on your machine, pick others. The same variables are read by compose and by the tests:

```bash
CADABRA_TEST_POSTGRES_PORT=55432 CADABRA_TEST_MYSQL_PORT=53306 make db-up test-integration
```

To run against servers you already have, set `CADABRA_TEST_POSTGRES_URL` and `CADABRA_TEST_MYSQL_URL` to admin connection URLs (the user must be able to create databases).

## Code Style

- Run `go fmt` on your code
- `go vet` must pass
- Avoid unnecessary abstractions. Keep it simple.
- Test the diff engine thoroughly. It is the core of cadabra.
- Anything that changes what cadabra reads from or writes to a database needs an integration test.

## License

By contributing, you agree that your contributions will be licensed under the MIT License.
