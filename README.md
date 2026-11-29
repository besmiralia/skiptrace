# skiptrace

Test impact analysis for Linux: record file inputs, skip unchanged passing commands.

## v1 CLI

```bash
go build -o skiptrace ./cmd/skiptrace
skiptrace doctor
skiptrace record --config skiptrace.json
skiptrace run --config skiptrace.json
skiptrace gc --config skiptrace.json
```

Config is **JSON** only: primary name `skiptrace.json` at the repository root. Search order matches [docs/spec.md](docs/spec.md) section 4.5 (`--config`, `SKIPTRACE_CONFIG`, `skiptrace.json`, `.skiptrace.json`, `.skiptrace/config.json`). Explicit test commands live in the path set by `tests` (typically `tests.json`). No auto-discovery.

Preparation overhead budget (default `5s`, not test runtime):

```json
"overhead": {
  "max_prepare": "120s",
  "max_ratio": 0.10,
  "on_exceed": "run-all"
}
```

Override on the CLI: `--overhead-budget 30s`, `--no-overhead-budget`.

See [docs/spec.md](docs/spec.md) for the full v1 specification.