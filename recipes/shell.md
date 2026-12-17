# Visible, tracked commands (independent of Python)

Use these APIs for **any** visible command, installer, build, or server. No uv, Python installation, interpreter session or other extension is required.

- `shell_command_start(command, cwd?, env?, shell?, outputFile?)` returns a UUIDv7 `shellCommandID` and state. Defaults: PowerShell on Windows; sh elsewhere. Shells are fresh, non-persistent; cwd/env do not carry between calls.
- `shell_command_status(shellCommandID)` reports state, PID, exit code, optional log path/error; no logs are inserted into context.
- `shell_command_list` lists commands owned by this PiG session.
- `shell_command_stop(shellCommandID)` requests process-tree termination, or dismisses a held failed-command terminal without changing its final result. Consult returned state if stopping takes time. Deliberate stop does not trigger another agent turn.

Completion/failure emits one **extension** follow-up: the model receives only full ID/outcome/exit code; the one-line user display fits a command preview plus exit code to the terminal width. Expand for full command, UUID, optional log path/error; no output dump. Idle resumes; busy queues. Do not poll or ask the user to announce completion. Long-running servers notify only on exit, not when ready: check their endpoint/startup log yourself. Tool cancellation stops waiting, not the process.

## Output

The runner exits immediately on success; the terminal application's profile controls whether its window closes. On failure it prints “Press Enter to close” and stays open for inspection. Command completion/status is reported immediately, not after Enter. Stop, reload, shutdown, or losing the control connection also closes a held runner. Explicitly stopped commands do not pause. No agent-added `pause`/`Read-Host` is needed.

The terminal prints the shell, cwd and submitted command before running it, then exit code and elapsed time. These headers/footers also appear in optional logs; do not put credentials in command text. This is not shell tracing: commands inside an invoked script need their own progress messages.

Omit `outputFile` for native animated progress. Output is user-visible only; the agent cannot recover it afterward. If diagnostics matter, supply a **new** log path (parent directory must exist). It tees combined stdout/stderr to the visible terminal and file; pipe detection may disable animation. Capture is raw bytes, potentially containing carriage returns/ANSI sequences; stdout/stderr interleaving is not guaranteed.

Read/search/tail the log using existing tools **when needed**, not every turn. No shell read/stdin actions. A command awaiting interactive input can be answered manually in its terminal; do not try to programmatically type into it through the Python stdin action.

Example server (Python already installed; substitute the absolute uv/interpreter paths):

```json
{"action":"shell_command_start","command":"uv run --no-project --no-sync --python <interpreter> python -u -m http.server --bind 127.0.0.1 8000","cwd":"<directory to serve>","outputFile":"<runtime>/http-server.log"}
```

Use `-u` for prompt Python logs. Bind locally unless exposing files/network service is explicitly authorized. Reload/shutdown stops managed processes. Logs are sensitive, retained, and unbounded; request/arrange rotation for noisy long-running servers. Shell failure exit codes follow the shell's semantics; use explicit fail-fast handling for multi-command scripts.
