# Invisible Playwright (first-class Windows/Linux option)

Verified against upstream 0.64.1 docs/source: Windows x86_64 and Linux x86_64; do not assume macOS support. Check the installed version before using these arguments. Current license is PolyForm Noncommercial with a separate commercial-use permission process: confirm suitability before business use. Never silently substitute a different browser.

Read bootstrap.md for uv targeting and chrome.md for shared typing, login, recovery and artifact rules. Install distribution `invisible-playwright` only when needed/approved. Query version via `importlib.metadata` before importing: current package imports can repair a mismatched core dependency.

Through uv in the intended environment:

```text
uv --system-certs run --no-project --no-sync --python <interpreter> invisible-playwright version
uv --system-certs run --no-project --no-sync --python <interpreter> invisible-playwright fetch
```

Use `version`/filesystem inspection first. `fetch` downloads missing engine/assets, verifies cached engines, and prints the resolved binary path. Only run it when needed/approved; do not invent a separate status subcommand. Passing an existing `binary_path` avoids relying on automatic binary discovery/download during launch.

Submit to `execute`; retain the manager and returned **BrowserContext** across calls:

```python
import os
import secrets
from pathlib import Path
from invisible_playwright import InvisiblePlaywright
profile = Path(os.environ['PIG_PYTHON_INVISIBLE_PLAYWRIGHT_PROFILE_DIR'])
seed_file = profile / 'pig-seed.txt'
if not seed_file.exists():
    seed_file.write_text(str(secrets.randbelow(2**31)), encoding='utf-8')
binary = Path(existing_binary)  # discovered/verified, not a guessed version path
if not binary.is_file():
    raise FileNotFoundError(binary)
manager = InvisiblePlaywright(
    binary_path=str(binary), profile_dir=profile,
    seed=int(seed_file.read_text(encoding='utf-8')),
    headless=False, humanize=True,
)
context = manager.__enter__()
page = context.pages[0] if context.pages else context.new_page()
```

`profile_dir` is the actual API, not Camoucat's `persistent_context`/`user_data_dir`; `binary_path`, not `executable_path`. Do not pass unsupported Camoucat options such as `canvas_noise`. `humanize=True` handles pointer motion; still use `pig_type(locator,text)` for paced typing. Save screenshots/downloads explicitly under the current session paths; save downloads before closing. Cleanup later: `manager.__exit__(None, None, None)` before stopping Python.

Do not wrap launch in a short-lived `with` block, reuse a profile concurrently, or discard a live browser merely because a tab closed. Stable profile seed preserves identity between launches. Launch can perform geo-IP lookups/asset work; inspect the installed version's behavior before assuming offline operation. Upstream also documents launch telemetry.

Source: https://github.com/oss-invisible/playwright (`src/invisible_playwright/launcher.py`, CLI, README). Examples are source-checked, not a claim that a browser binary was downloaded/launched during extension validation.
