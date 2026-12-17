# Installed Chrome via Playwright

Read bootstrap.md for environment/package commands. Ensure `playwright` is installed in the target environment. Discover installed Chrome using OS paths/commands; if missing, report rather than downloading Chromium or substituting another browser. No `playwright install` is needed for `channel='chrome'`.

Submit to `execute`; keep these objects alive across calls:

```python
import os
from pathlib import Path
from playwright.sync_api import sync_playwright
pw = sync_playwright().start()
context = pw.chromium.launch_persistent_context(
    user_data_dir=os.environ['PIG_PYTHON_CHROME_PROFILE_DIR'],
    channel='chrome', headless=False, no_viewport=True,
    accept_downloads=True,
    downloads_path=os.environ['PIG_PYTHON_DOWNLOADS_DIR'],
)
page = context.pages[0] if context.pages else context.new_page()
```

Use `pig_type(locator, text)` for ordinary single-line typing (35 ms/character). Clear replacements explicitly, verify value, then submit separately. Human-like timing is not a guarantee against authentication challenges. User handles login/MFA; never share cookies/profiles or launch a profile twice.

For stale handles, inspect all live contexts/pages and reacquire by URL/title; a closed tab does not imply the browser is gone. Only relaunch if no usable browser remains. Prefer button locators over nested text; canvas content may require screenshots/coordinates.

```python
page.screenshot(path=str(Path(os.environ['PIG_PYTHON_SCREENSHOTS_DIR']) / 'page.png'))
# For an actual Playwright Download object, before context.close():
# download.save_as(str(Path(os.environ['PIG_PYTHON_DOWNLOADS_DIR']) / 'report.pdf'))
```

Later cleanup: `context.close(); pw.stop()`, then stop the Python session. Never use a short-lived `with sync_playwright()` block if subsequent calls need the browser.
