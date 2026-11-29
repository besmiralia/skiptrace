# skiptrace

Test impact analysis for Linux: record file inputs, skip unchanged passing commands.

## v1 CLI

```bash
go build -o skiptrace ./cmd/skiptrace
skiptrace doctor
skiptrace record --config skiptrace.yaml
skiptrace run --config skiptrace.yaml
skiptrace gc --config skiptrace.yaml
```

Config: `skiptrace.yaml` (see `testdata/fixtures`). Explicit test commands live in the path set by `tests:` (typically `tests.yaml`). No auto-discovery.

Overhead budget (preparation time before tests, default `5s`) is configurable:

```yaml
overhead:
  max_prepare: 120s   # raise on large repos
  max_ratio: 0.10
  on_exceed: run-all
```

See [docs/spec.md](docs/spec.md) for the full v1 specification.