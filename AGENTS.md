# Maintaining pig_python

## Maintenance rules

- Distribute the whole extension folder: prebuilt executable and `recipes/` at the root, buildable source and `worker.py` under `src/`. The binary avoids requiring Go; standalone-binary distribution is not a goal. Read recipes/worker directly from the extension directory, never embed/extract/copy them into LocalAppData. No auto-discovery shim, automatic compilation at load time, or unsolicited settings edits.
- Avoid file proliferation: group registration/rendering/lifecycle in `main.go`, interpreter/provisioning in `python.go`, tracked shell processes in `shell.go`, and core tests in one file. Keep genuinely platform-specific files separate. Do not create single-function files or split files merely to satisfy arbitrary line counts.
- Keep model context lean: stable tool description, recipes read on demand, bounded incremental output, and compact completion messages. Put full command/metadata in expandable renderer details rather than repeating it in model-facing notifications. UI abbreviation must not remove IDs/data from the underlying transcript.
- Keep shell commands independent: `shell_command_*` must work without uv, Python, or an interpreter session. Reuse that process machinery for provisioning rather than creating a separate installer runner.
- Default `start` ensures only routine uv/private-Python/`pip-system-certs` prerequisites, visibly and without an extra approval dialog. Check certificate startup on reuse too; never disable TLS verification or upgrade healthy dependencies unnecessarily. Task-specific packages/browser assets remain separate. Explicit `python` is validated for certificate support but bypasses provisioning. Do not silently elevate or broaden the requested task.
- Preserve existing state: never silently overwrite broken environments, browser profiles, or existing log files; do not upgrade dependencies unnecessarily. Reuse installed binaries/assets and never silently substitute browsers.
- Update documentation with behavior: keep the tool contract and relevant recipes accurate and succinct. Verify installed/upstream browser APIs rather than guessing options. Do not stuff all browser recipes into the always-visible description.
- Explain non-obvious constraints beside the code: notification ownership/races, cancellation versus termination, and byte-offset handling. Prefer short comments explaining why, not narration or a transcript of design discussions. Do not add large design documents or UI mockup archives by default.

## Test policy — user preference

Keep the permanent test suite small and behavior-focused. Do not add a regression test for every implementation change.

Keep tests for important, non-obvious failures:
- Python state persistence, stdin, stdout/stderr, and cleanup.
- Incremental reads: no lost, duplicated, or corrupted output; bounded responses.
- Automatic completion delivery, no redundant notifications, and session isolation.
- Shell capture, exit codes, stopping, and preventing log overwrite.
- First-use provisioning/reuse and preserving existing environments. Installation/network-dependent checks must remain opt-in.

Do not keep UI/layout/snapshot/icon/truncation tests, documentation wording/action-count assertions, standard-library tests (such as UUID uniqueness), or tests that merely restate implementation details/known limitations.

One-off manual or scripted checks are welcome during implementation, including visual checks and real terminal/browser checks. They do not automatically belong in the maintained suite. Do not introduce test frameworks, fixtures, or mocks solely to cover low-value details.

Before adding a permanent test, ask: could this fail unnoticed and break a workflow the user actually cares about? If not, prefer a one-off check. Do not add automated tests to enforce this test policy itself.
