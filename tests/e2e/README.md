# Browser regression tests

Run from this directory with Node.js 20 or newer:

```bash
npm ci
npx playwright install chromium
npm test
```

On Linux, install browser system dependencies with
`npx playwright install --with-deps chromium` instead.

The test starts a temporary server on `127.0.0.1`, serves assets from
`services/web/ui/`, and mocks the Podsync API. It checks navigation, filters,
pagination, settings, subscriptions, polling, both themes, layouts from 280 to
951px, and a 300-feed library. It also checks axe-core accessibility rules,
combobox keyboard selection and cancellation, disabled controls, dynamic options,
required validation and form reset. It does not need a running Podsync instance
or credentials.
The UI's scripts, styles, and fonts are bundled in the repository. The test
blocks external HTTP(S) requests and fails if the UI attempts one. Once npm
dependencies and Chromium are installed, it does not need internet access.

Screenshots are written to a temporary `podsync-ui-*` directory whose path is
printed by the test. Set `PLAYWRIGHT_CHROMIUM_EXECUTABLE` to use an existing
Chromium executable instead of the browser installed by Playwright.

Run this suite locally for browser changes. The dependency-free UI tests
remain in `services/web/` and can be run locally as well.

Theme values live in `tokens/podsync.json`. From the repository root, regenerate
both UI copies with `python3 scripts/build_podsync_theme.py`, or check them with
`python3 scripts/build_podsync_theme.py --check`.
