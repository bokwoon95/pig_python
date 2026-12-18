# Camoucat: inspect first, visible persistent launch

Read bootstrap.md for uv/environment commands and chrome.md for shared typing, artifact, recovery and login rules. Never silently substitute bare Playwright Firefox.

1. Check package version with `importlib.metadata.version('camoucat')` (no package import).
2. Run through uv in the intended environment: `python -m camoucat --help`, then `python -m camoucat list installed --path` to list existing builds/paths without fetching. `python -m camoucat path` prints the install directory, not the executable; inspect that directory to locate the actual binary. `python -m camoucat version` reports package/browser/storage information. These commands were source-checked against the installed CLI; recheck help if the version differs.
3. Only missing/approved assets: `uv --system-certs run --no-project --no-sync --python <interpreter> python -m camoucat fetch`.

A new environment does not require a new browser. Do not invoke a resolver that auto-downloads merely to test presence. Browser binaries, fingerprint data and add-ons are separate assets; inspect platform/version compatibility. For a discovered existing binary, submit to `execute`:

```python
import os
from pathlib import Path
from camoucat.sync_api import Camoucat
from camoucat.humanize import raw
binary = Path(existing_binary)  # discovered actual path, never a guessed version
if not binary.is_file():
    raise FileNotFoundError(binary)
manager = Camoucat(
    executable_path=str(binary), persistent_context=True,
    user_data_dir=os.environ['PIG_PYTHON_CAMOUCAT_PROFILE_DIR'],
    headless=False, no_viewport=True, humanize={"keyboard": raw()}, canvas_noise=False,
    accept_downloads=True,
    downloads_path=os.environ['PIG_PYTHON_DOWNLOADS_DIR'],
)
context = manager.__enter__()
page = context.pages[0] if context.pages else context.new_page()
```

Keep the keyboard channel raw: use `humanize={"keyboard": raw()}`, not `humanize=True`. Omitted mouse/scroll channels remain humanized. Use `pig_type(locator,text)` for ordinary single-line typing with a requested fixed 35-ms delay; browser/OS overhead can lengthen actual intervals. Myuri keyboard humanization intercepts `press_sequentially`, replaces its delay and can inject typing mistakes or add Shift to uppercase shortcut keys. Clear replacements explicitly, verify the exact value, then submit separately; prefer lowercase shortcuts such as `Control+a`. This configuration must be supplied when launching/attaching a fresh context; do not try to attach a second humanizer to an already-attached context. `canvas_noise=False` preserves canvas readback (e.g. PDF thumbnails). Retain manager/context/page between calls, not in a short-lived `with` block. Cleanup later: `manager.__exit__(None, None, None)` before stopping Python. Check installed-version docs when launch options change; do not automatically upgrade.

References: https://pypi.org/project/camoucat/ and https://github.com/daijro/camoucat .
