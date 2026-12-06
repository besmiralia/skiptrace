# Python

Eligible `pytest` and `python -m unittest discover` commands become one command per test file when there are two or more files. A change under one file, or in a module only that file imports, reruns that file. The others stay skipped.

skiptrace reads the tree and the pytest config. It does not run pytest's collector.

```json
{
  "commands": [
    {
      "name": "py",
      "argv": ["python3", "-m", "pytest", "-q", "tests"],
      "cwd": "."
    }
  ]
}
```

The name gains the file path: `py` and `tests/test_orders.py` become `py/tests/test_orders.py`. Filename patterns default to `test_*.py` and `*_test.py`. `pytest.ini`, `.pytest.ini`, `pyproject.toml` (`[tool.pytest.ini_options]`), `tox.ini` (`[pytest]`), and `setup.cfg` (`[tool:pytest]`) supply `python_files`, `testpaths`, `norecursedirs`, and `addopts` when those files parse. `--ignore` and `--ignore-glob` are honored.

Point `argv` at the interpreter that has the test dependencies, for example a virtualenv's `python`. Set `PYTHONDONTWRITEBYTECODE=1` in the environment so Python opens the `.py` files instead of cached bytecode. A `.pyc` read is mapped back to its source when that source is in the repository.

The standard-library runner works the same way:

```json
{
  "commands": [
    {
      "name": "py",
      "argv": ["python3", "-m", "unittest", "discover", "-s", "tests", "-p", "test_*.py"],
      "cwd": "."
    }
  ]
}
```

For unittest discovery, the import root must match the command's working directory. The root is `-t` when you pass it, and the start directory otherwise. With a different start directory and `-t .`, the start directory must be a package. For example, use `discover -s tests -t .` when `tests` is a package. The child command is `python -m unittest <file>` plus the flags that are not discovery options.

You can still write one entry per file yourself. A single file is already one command and is left as written.

## What stays one command

- One file, or zero files.
- A node id that contains `::`.
- An unknown flag that might consume the next argument.
- A config or `addopts` value that does not parse.
- Suite-wide failure limits: `pytest -x`, `--exitfirst`, `--maxfail` (including config and environment addopts), and unittest `-f` / `--failfast`.
- Shared outputs and cache selection: `--junitxml`, `--cov`, `--lf`, `--ff`, `--nf`, `--sw`, `--doctest-modules`, `--pyargs`, `--override-ini`, `--collect-only`.
- Unittest discovery with Python's safe-path or isolated mode, and `python -m unittest` with no arguments.

Put `-p no:cacheprovider` in the argv when the command should not use the pytest cache. A cache file the command both reads and writes, and that is not listed in `outputs`, makes the record unusable, so the test runs next time.

## What reruns the file

These files are inputs of every Python command when they exist: `pyproject.toml`, `setup.cfg`, `setup.py`, `tox.ini`, `pytest.ini`, `.python-version`, `requirements*.txt`, `constraints*.txt`, `poetry.lock`, `uv.lock`, `Pipfile.lock`, and `pdm.lock`. Every `conftest.py` from the command's directory up to the repository root counts too, including one that is absent.

Installing a new version of a dependency changes the Python fingerprint, so every Python command reruns. A new file in a directory the command listed also reruns it.

## Names after the split

`always_skip` of `py` skips that entry before it is split. `always_run` of `py` runs every file it expands to, except a file whose own name matches `always_skip`. After the split the name is `py/tests/test_orders.py`.
