# Obserp Data Factory storage

The CLI and daemon, including the daemon started by the desktop launcher, default to `$HOME/.local/share/obserp/data-factory`. The directory is separate from the PostgreSQL cluster and native backups. Startup selects and validates the root before opening the graph to recover interrupted jobs. An explicit `DATA_FACTORY_HOME` must name an existing absolute directory. If selection fails, check the directory and its permissions or set a valid absolute override before retrying.

## Keep an existing Obserp store

Use the original store only after the machine operator verifies its path and workspace against existing installation records, such as a known-good launch configuration and the profile's provisioning record. A directory name, a database file or a copy of SQLite's main file is insufficient evidence. A committed workspace binding may still be in the WAL.

Set `DATA_FACTORY_HOME` to the verified directory in the environment that starts the daemon or desktop launcher and each CLI command. For example, after verifying the existing legacy directory:

```sh
export DATA_FACTORY_HOME="$HOME/.data-factory"
obserp-cli data-factory status --json
```

The override wins even when a dedicated store exists. Use the verified directory's direct path instead of a symlink or case alias to the legacy location. This keeps the existing workspace and recorded model and runtime trust with the same store. Root selection keeps data, trust and workspace bindings in their original store. An explicit `bind-workspace` command still enforces the existing workspace binding.

Commands that use the graph may initialize its schema. `status` may refresh the store's profile cache. An in-memory fixture uses its own temporary Data Factory directory or an existing directory named by `OBSERPD_FIXTURE_DATA_FACTORY_HOME`. A temporary directory failure stops fixture startup.

## Downgrade

Before starting an older CLI or launcher, set `DATA_FACTORY_HOME` to the absolute directory you currently use in its launch environment. For a dedicated store, set `DATA_FACTORY_HOME="$HOME/.local/share/obserp/data-factory"` before launching the older version. Older binaries default to `$HOME/.data-factory` when unset. Confirm that the older version supports the selected store's schema and trust configuration before using it. Leave both directories in place so you can return to the intended store.
