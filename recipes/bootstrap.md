# Python prerequisites and packages

**Normally just call `start`.** With no explicit `python`, it ensures uv and a private environment automatically, announces preparation, opens a visible tracked terminal if needed, waits, then starts the session. No separate approval dialog, bootstrap prompt, sleeps, or agent polling. Routine start authorizes only uv, managed Python and `pip-system-certs`, not unrelated packages, browser installation or elevation.

It reuses healthy installations; otherwise obtains managed Python 3.13 through uv and creates `<runtime>/.venv`. It never replaces an incomplete/broken environment, upgrades an existing working interpreter, or modifies system Python. Explicit absolute `python` bypasses automatic preparation but must already have active `pip-system-certs`; otherwise start reports an error without modifying it.

If uv is missing, the official Astral installer is run with `UV_UNMANAGED_INSTALL=<runtime>/tools/uv`, without PATH/profile edits. Windows uses `https://astral.sh/uv/install.ps1`; POSIX uses `https://astral.sh/uv/install.sh` (curl required). Existing uv on PATH or in the usual user locations is reused. A cross-process lock prevents concurrent provisioning; don't remove a lock while another instance is active.

Cancellation stops waiting, not the installation. The returned error identifies `shellCommandID`; it remains tracked and can be stopped. No Python session is started by a cancelled call. After provisioning finishes, call `start` again. Interrupted/incomplete environments require inspection, never silent deletion.

## System certificates

Every normal `start` checks the managed venv for `pip-system-certs` and verifies that its `.pth` hook enabled system trust in a fresh interpreter. If missing, it is installed visibly under the preparation lock using `uv --system-certs pip install --python <managed-python> pip-system-certs`. Healthy installations are not upgraded and the venv is not recreated. A present but inactive/broken hook is an error; TLS verification is never disabled.

The hook applies when that venv's Python starts, including `python -m camoucat` and ordinary child Python processes. Restart existing Python sessions after installation. `uv --system-certs` only covers uv's own connections; retain it as well. `-S`, other interpreters/environments, and non-standard TLS implementations are not covered. Shell actions do not run environment setup.

## Task-specific packages / modules

`start` reports `python`, `uv`, and runtime/artifact paths. Use those **absolute paths**, since provisioning does not change the extension's PATH. Every shell command is fresh: repeat variable assignments each call. Read only the selected browser recipe before installing its assets.

PowerShell (substitute returned paths):

```powershell
$U = '<returned uv executable>'
$P = '<returned Python interpreter>'
& $P -c "import importlib.metadata as m; print(m.version('camoucat'))"
# Only when missing/requested:
& $U --system-certs pip install --python $P camoucat
# Run in this exact environment, without project discovery/sync:
& $U --system-certs run --no-project --no-sync --python $P python -m camoucat --help
```

POSIX:

```sh
U='<returned uv executable>'; P='<returned Python interpreter>'
"$P" -c "import importlib.metadata as m; print(m.version('camoucat'))"
"$U" --system-certs pip install --python "$P" camoucat
"$U" --system-certs run --no-project --no-sync --python "$P" python -m camoucat --help
```

Use `shell_command_start` for these visible package/module commands. Wait for the completion follow-up before dependent steps; no polling. `uv run … invisible-playwright fetch` is another documented entry-point form. Package presence is not binary readiness: inspect existing browser binaries/assets before fetching. Avoid `uv add` unless intentionally editing a project's dependencies. Never disable TLS verification. Installation permission doesn't authorize unrelated changes.
