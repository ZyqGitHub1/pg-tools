# Changelog

All notable changes to this project are documented here.
The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.2.0] - 2026-12-09

### Added

- `--analyze`: print the per-table row counts using only `SELECT count(*)`.
  No DELETE is issued, so it works on read-only replicas and with
  SELECT-only grants. Plan strategy only; incompatible with `--apply`.
- `--yes`: skip the confirmation prompt for automation.
- `--help`: GNU-style usage text; both `--flag=value` and `--flag value`
  are accepted, and `--` ends option parsing.

### Changed

- **Breaking:** a dry run is now the default. Rows are deleted only when
  `--apply` is given.
- **Breaking:** all options are GNU-style long options (`--dsn`,
  `--strategy`, ...); the old `-dry-run` flag is gone.
- `--apply` asks `[y/N]` before touching the database. A non-interactive
  stdin or EOF counts as "no" and exits with code 1.
- Options must now precede the positional `<table> <column> <value>`.

### Fixed

- An unqualified table name (e.g. `room`) never matched the
  schema-qualified foreign key graph, so the delete plan collapsed to the
  root table and every child was found only through FK-error recursion.
  The root name is now resolved through `search_path`; plans and
  `--analyze` counts match what is actually deleted.

## [0.1.0] - 2026-10-21

### Added

- Recursive delete CLI: clears foreign key references first, then the
  target row, all inside one transaction.
- `plan` strategy: reads the whole FK graph at startup, topologically
  sorts it and deletes children before parents.
- `detail` strategy: reproduces the original TS script by parsing the key
  value out of the PostgreSQL error detail.
- `schema.table` names, composite foreign keys (plan) and
  self-referencing tables; parameterized SQL and quoted identifiers.
- `-dry-run`, `-strategy`, `-max-statements` and `-version` flags, plus a
  per-table row count summary.
- Bilingual README and a release workflow that cross-compiles six targets.
