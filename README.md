# pig_python

**Visible tracked shell commands + persistent main-thread Python.** Shell commands work independently: no Python, uv, interpreter session, or other extension required. Use them for installers, builds, services, or any command the user should see while the agent tracks its lifecycle.

Trusted execution, not a sandbox.

## Actions

| Action | Inputs / behavior |
|---|---|
| `shell_command_start` | `command`, optional `cwd`, `env`, `shell`, `outputFile`; returns `shellCommandID` |
| `shell_command_status` | `shellCommandID`; state/exit code/metadata, no logs |
| `shell_command_list` | List this PiG session's commands |
| `shell_command_stop` | `shellCommandID`; terminate process tree, or dismiss a held failed-command terminal |
| `start` | Optional absolute `python`, `cwd`, `env`; ensures default uv/private Python automatically; returns `sessionID`, interpreter/uv paths and artifacts |
| `execute` | `sessionID`, `source`; execute in persistent namespace |
| `read` | `sessionID`; unread output and execution status |
| `input` | `sessionID`, `text`; stdin to running code, not new source |
| `interrupt` | `sessionID`; SIGINT on POSIX, unsupported on Windows |
| `list` | List this PiG session's Python sessions |
| `stop` | `sessionID`; terminate interpreter/tree, losing variables |

`execute`/`read`/`input`/`interrupt`: `waitMs` default 5000, 0–30000; `maxChars` default 4000, 1024–16000 (output-byte budget, metadata separate). Return state, incremental stdout/stderr, `moreOutput`, log paths, and a one-time exception summary/full traceback path when applicable. Log offsets advance only for returned bytes. New executions get new logs; background child output can outlive a snippet. Exceptions do not undo side effects.

All IDs are stdlib UUIDv7 (`sessionID`, internal/notification `executionID`, `shellCommandID`). Full IDs remain in transcript. Compact cards have plain-text status/exit/error metadata on the header; following rows are source/output, not metadata. Source and unlabeled output are separated by exactly one blank line. Outer blank output lines are display-trimmed without losing indentation/internal blank lines. Expand for full source/output followed by a blank line and merged call/result metadata (each key once; returned values take precedence); no metadata appears between source and output. Expansion reveals only that response, not additional log contents. Command previews fit actual terminal columns with space reserved for the exit code.

## Background completion

The interactive footer always reserves a status line: `Python: 2 idle, 1 executing · Shell: 1 running`, or `Python: — · Shell: —` when empty. Counts belong to the current PiG session; completed snippets leave their live interpreter idle, while exited interpreters and finished shell commands are excluded. A local one-second timer refreshes changed counts without invoking the model or reading logs. The line uses the active theme's `dim` foreground to match the built-in footer and follows theme changes. Existing footer content is unchanged.

Shell exit and Python execution that returned `running` produce one extension-attributed follow-up: idle resumes, busy queues. No agent polling/user completion prompt; no output dump. Python completion already observed by a response suppresses pending notification. Deliberate stop suppresses follow-ups. Status/read remain available on demand. A server being `running` is not a readiness signal.

Shell completion is one line: `pig_python · <width-fitted command> · exit 0`. Full command/UUID/log path are renderer details when expanded; the model receives only the ID/outcome/exit code, not the repeated command. Intentional stops show `stopped`, not a synthetic error.

Monitors have extension-owned lifetime; stale contexts/session IDs prevent cross-session notifications. Shutdown stops managed processes. Notifications are best-effort across host disconnection/reload, not a durable exactly-once queue; no automatic resumption after restart.

## First use

Call `start` without a special bootstrap prompt. It reuses uv/healthy private Python and checks `pip-system-certs` on every managed start, or announces preparation and provisions missing prerequisites in a visible tracked terminal before continuing. No extra approval dialog, model polling, system-Python replacement, task-specific package/browser installation or elevation. New environments use uv-managed Python 3.13. Broken environments are reported, never overwritten. Explicit `python` bypasses provisioning but is checked for active `pip-system-certs`; missing or inactive support is an error, not permission to modify that environment. If uv is absent, its official installer uses a private directory without PATH/profile edits. Aborting start stops waiting (not provisioning); it returns the tracked shell ID, and a later `start` reuses the completed environment.

`pip-system-certs` is a routine managed-venv prerequisite. Its `.pth` startup hook enables OS certificate trust for the worker and ordinary CLI/child Python processes using that venv, not only for uv. Startup verifies the hook in a fresh interpreter; missing packages are installed under the existing preparation lock, without upgrading healthy installations. Existing Python processes must be restarted after installation. Python `-S`, other environments and libraries with independent TLS stacks are outside this guarantee. Keep `uv --system-certs` for uv's own networking; never disable TLS verification.

## Output and terminals

For file downloads, especially large ones, first use `pig_python` with `shell_command_start` and system curl so progress is visible. If that fails, fall back to downloading through a browser instance.

- Each shell window prints the shell, working directory and submitted command before execution, then the exit code and elapsed time afterward. This does not make the tool blocking. Avoid putting credentials in command text; commands are visible in the terminal and optional log.
- Shell capture **off by default**: inherited terminal streams preserve native animation; agent sees no output.
- Optional `outputFile`: exclusively create combined stdout/stderr tee log, including the command header and exit/timing footer; refuse overwrite. Piped programs may simplify animation. Read/search files only when needed. Raw logs may contain ANSI/redraw sequences; no guaranteed ordering across streams.
- Python: per-execution disk-backed stdout/stderr and incremental reads; control socket is separate from output/stdin.
- Supported terminal launchers: Windows new console; macOS Terminal; Linux `x-terminal-emulator`/`xterm`. Missing graphical terminal is an error, not silent headless substitution. Success exits the terminal runner immediately (the terminal application's settings govern window closure). Failure keeps the runner/window open with “Press Enter to close,” but command status and completion are reported immediately. Enter, `shell_command_stop`, reload, or shutdown dismisses a held window; explicit stops do not pause. Capture if diagnostics must remain available after the window closes.
- Native shells have their own exit-code semantics. Use fail-fast scripts or explicit exit codes for multi-step commands. No shell stdin API; user may interact in the native window.

## Agent recipes

Recipes are ordinary files under `recipes/` beside the executable. The tool description points directly there; no embedding, extraction or LocalAppData copies. Edit recipes without rebuilding. Read only what is needed:

- [Bootstrap](recipes/bootstrap.md): automatic first-use `start`; task-specific package/module commands.
- [Shell](recipes/shell.md): independent commands, services, capture, cancellation.
- [Chrome](recipes/chrome.md): installed Chrome via Playwright, no Chromium download.
- [Camoucat](recipes/camoucat.md): existing binaries/assets, raw keyboard and optional humanized mouse/scroll.
- [Invisible Playwright](recipes/invisible-playwright.md): Windows/Linux option, verified API, persistent profile and paced typing.

Browser text entry uses `pig_type(locator, text)` with a requested fixed **35-ms** delay, no synthetic mistakes. For Camoucat, launch with `humanize={"keyboard": raw()}` after `from camoucat.humanize import raw`; omitted mouse/scroll channels may remain humanized. Do not use `humanize=True` or myuri keyboard typing around this helper: it overrides the delay and shortcut behavior. Clear replacements, verify the value and submit separately. Browser/OS scheduling can add overhead; 35 ms is not a real-time guarantee. The helper's existing default remains unchanged.

Runtime is `<OS user cache>/pig_python` (macOS Application Support), for environment, profiles, session artifacts and failed-setup diagnostics only. Successful setup debris is removed. `src/worker.py` is run directly from the extension; no runtime source copies. Shared browser profiles live under `profiles/`; never use concurrently. `PIG_PYTHON_*` paths and `pig_type` are available in each Python worker. Artifacts/profiles may contain credentials; retained without automatic cleanup or quota. Do not print/copy tokens or share profiles. Browser login/MFA belongs to the user. Installation permission does not authorize unrelated business actions.

## Build / review / load

Maintainers and coding agents: read [AGENTS.md](AGENTS.md), especially the small, behavior-focused test policy.

Requires Go 1.27+ and PiG's staged SDK; no third-party Go dependency beyond PiG SDK. End users of the executable need neither Go nor Python for shell actions.

```powershell
.\build.ps1
pig install .\pig_python.exe --validate-only --json
pig -e .\pig_python.exe
```

`build.ps1` is a sh/PowerShell polyglot: on macOS/Linux run `sh ./build.ps1` (or `./build.ps1`). Both branches visibly label the test, vet, and compile commands; they test, vet, and build; output is `pig_python.exe` for Go's Windows target, otherwise `pig_python`. Builds use `-trimpath -ldflags="-s -w -buildid="` to remove local paths, debug symbols, and the build ID; no executable packer is used. Compilation writes a staging executable before publishing to the original path. On Windows the previous executable is renamed into `.build/pig_python.previous-*.exe` so a loaded image need not be overwritten; backups are retained, and a failed publish attempts to restore the original. No launcher/settings path change is needed.

Maintained tests cover behavior: Python persistence/stdin/output/cleanup, incremental reads without lost or repeated bytes, automatic completion and session isolation, shell capture/exit/stop, and safe bootstrap/reuse. No UI snapshots/layout checks, documentation wording assertions, or standard-library UUID tests. Set `PIG_TEST_PYTHON` to an existing interpreter with active `pip-system-certs` for Python tests; `PIG_TEST_BOOTSTRAP=1` opts into fresh-environment provisioning (may download managed Python). Default tests never install dependencies. Visual/browser checks are one-off manual checks, not part of the permanent suite.

Distribute the whole extension folder: executable, `recipes/`, `src/`, README and build instructions. The binary avoids requiring Go; it is not a standalone distribution. `src/worker.py` must accompany it. Exclude `.build/` from distribution ZIPs.

Source is grouped by responsibility: `main.go` (registration/rendering/lifecycle), `python.go` (provisioning/interpreter), `shell.go` (tracked commands), platform-specific process files, `worker.py`, and one core test file. No top-level source entrypoint or discovery shim: select the executable explicitly (see `settings.example.json`), never `src/`. On macOS/Linux distribute the corresponding executable named `pig_python`.

The build script uses a local `.build` modfile; no machine-specific SDK path is committed. Explicit `-e` testing does not change settings. Close browsers before stopping/reloading. New names/IDs/runtime intentionally do not migrate old sessions.
