# Podsync Admin UI design system

This guide describes the visual language and interaction rules for the Podsync
web admin console. Follow the existing interface and implementation; do not
import another product's brand or invent components that the application does
not use.

## Visual direction

Podsync is a practical, information-dense control panel for managing podcast
feeds, episodes, downloads, and server health. Keep the interface calm, legible,
and task-focused. Use the Catppuccin Latte (light) and Mocha (dark) themes,
clear hierarchy, restrained decoration, and consistent controls. Prefer useful
status and operational detail over promotional imagery or decorative effects.

The console is English-only. User-provided titles, descriptions, and episode
metadata are content and must remain as entered; English-only applies to the
interface chrome and application-provided defaults. Transliterate Cyrillic
identifiers where required, but preserve their original display text.

## Theme and token sources

`tokens/podsync.json` is the canonical source for theme primitives and semantic
roles. `scripts/build_podsync_theme.py` generates the marked theme block in
`services/web/ui/admin.css` and mirrors it to `html/admin.css`. Never edit the
generated block by hand. After changing tokens, run from the repository root:

```bash
python3 scripts/build_podsync_theme.py
python3 scripts/build_podsync_theme.py --check
```

Use the existing CSS custom properties (`--ctp-*`, semantic `--bg-*`,
`--text-*`, and control tokens) rather than hard-coded colors. Both UI asset
copies must remain in sync. The application defaults to Latte and selects the
active theme through `data-theme="latte"` or `data-theme="mocha"`.

### Semantic color roles

| Role | Tokens / usage |
|---|---|
| Main page | `--ctp-base`, `--bg-app` |
| Cards and navigation surfaces | `--ctp-mantle`, `--bg-card`, `--bg-navbar`, `--bg-sidebar` |
| Raised and nested surfaces | `--ctp-surface0`, `--ctp-surface1`, `--ctp-surface2` |
| Primary text | `--ctp-text`, `--text-color` |
| Secondary text | `--ctp-subtext1`, `--ctp-subtext0`, `--text-muted` |
| Main action / active emphasis | `--ctp-mauve`, `--btn-primary-bg`, `.btn-brand` |
| Informational emphasis | `--ctp-blue`, `--ctp-sapphire`, `--ctp-teal` |
| Success, warning, danger | semantic `--text-success`, `--text-warning`, `--text-danger`; status-specific palette tokens |
| Focus | `--focus-width`, `--focus-offset`, and a theme-visible accent |

Use the semantic role appropriate to the content; do not use accent colors as
arbitrary decoration. Never assume that the same foreground works on an accent
background in both themes. Verify the actual text/background pair in Latte and
Mocha, including hover, focus, disabled, validation, and tinted-surface states.

## Typography and layout

Use the system sans-serif stack already defined by the UI. Use the existing
monospace stack for code and technical identifiers. Do not introduce a new web
font or gradient heading without an explicit product-design decision.

The admin is a compact operational interface: preserve clear page titles,
readable labels, and scannable metadata without wasting space. Reuse existing
spacing, radius, and control-size variables. Keep cards and panels visually
separated through surface and border contrast; avoid adding shadows, blur, or
other effects as a substitute for hierarchy.

The layout uses a persistent sidebar on wide screens and a collapsible
navigation pattern on smaller screens. Follow the breakpoints and responsive
rules in `services/web/ui/admin.css`; do not add competing breakpoint systems.
Prevent page-level horizontal overflow. For wide data, constrain scrolling to
the relevant region. Keep touch actions usable on mobile; shared action buttons
use at least 44px height, while documented compact desktop controls may be
smaller.

## Components and interaction patterns

- **Buttons:** Use the shared button classes. `.btn-brand` is the primary
  action; secondary, outline, and danger actions must retain their established
  semantic styles. Prefer one filled primary action per view; repeated or
  secondary accent actions use the existing outline style. Paired modal/card
  actions follow the existing 105px minimum width and 35px desktop height where
  applicable. Mobile action controls use at least 44px height. Compact schedule
  presets retain the documented 24px desktop minimum.
- **Cards and panels:** Use the established surface and border tokens. Hover
  changes must remain subtle and must not be the only indication that an item
  is interactive.
- **Forms:** Provide persistent labels, preserve native validation behavior,
  associate help and error text with the relevant field, and show required or
  optional state clearly. Placeholders are not labels.
- **Single-choice fields:** Use the shared `podsync-select` in `select.js`.
  Preserve its value/options/disabled/reset behavior, bubbling `input` and
  `change` events, and accessible combobox/listbox semantics. Keep its keyboard
  support (Arrow keys, Home/End, typeahead, Enter, Space, Escape, Tab), label
  association, and popover-layer behavior intact.
- **Status and badges:** Use text and/or an accessible icon as well as color.
  Tinted fills may use the existing RGB variables, but check text contrast in
  both themes. Keep the status meaning consistent across the library, feed
  detail, and system views.
- **Dialogs:** Use `closeModal(modalId)` for closing so instance creation and
  backdrop cleanup are handled. Do not call
  `bootstrap.Modal.getInstance(el).hide()` directly; it can return `null`.
- **Icons:** Follow the icon family and sizing already used in the UI. An
  icon-only action needs an accessible name and a visible focus indicator.

## Product-specific interface rules

Keep existing information architecture and behavior recognizable:

- The library supports card and list views, filters, status counts, and disk
  usage information.
- Feed detail separates episodes, settings, and synchronization history.
- Preserve established search, filtering, sorting, playback, retry, and
  subscription actions when changing related views.
- Group settings by domain (Sources & downloads, System, Access & integrations)
  with nested tabs for subpages; preserve existing deep links and show only the
  active pane.
- Episode search, status, duration, and sort controls share one aligned row at
  768px and above. Below that, stack and wrap them without horizontal overflow.
- Keep the sticky mini-player's play/pause, seeking, -15/+30 second controls,
  playback speed, codec/bitrate metadata, chapter navigation, and close action.
  Reserve page space while it is visible so content is not obscured.
- Keep Download Scope distinct from retention. When `page_size` or `keep_last`
  changes, communicate that active work is cancelled and a fresh update is
  queued.
- System backup must state whether secrets are included. Keep restore disabled
  until inspection succeeds, preview manifest counts, keep `preserve_paths`
  enabled by default, and require confirmation before replacing state.
- Show installed/latest versions and platform eligibility for Podsync updates.
  Do not offer installation for Docker or unsupported replacement platforms.
- In the Firefox popup, request optional host access only for the configured
  Podsync origin. Show maximum video resolution only for Video; after successful
  enqueue, keep the popup open with the feed name and episode ID. Reject
  unsupported and look-alike hosts before sending credentials or content.
- Serve Bootstrap, Bootstrap Icons/fonts, and QRCode.js locally; do not add CDN
  dependencies to the admin console.
- Keep UI assets mirrored byte-for-byte between `services/web/ui/` and `html/`.
  The embedded SPA uses precompressed assets, content-derived ETags,
  `Vary: Accept-Encoding`, and revalidation cache headers; fonts are immutable.

Treat these as constraints, not a request to add every feature to every screen.
For current behavior, consult the UI and `AGENTS.md`.

## Accessibility, responsive behavior, and states

Target WCAG 2.2 AA. Verify at least 4.5:1 contrast for normal text and 3:1 for
large text and meaningful non-text controls, as applicable. Evaluate rendered
colors, not just token names. Provide visible `:focus-visible` indicators,
logical tab order, semantic markup, accessible names, keyboard operation, and
status/error information that is not conveyed by color alone. Respect
`prefers-reduced-motion` and browser zoom.

When a view has asynchronous data, preserve distinct loading, empty, error, and
success states. Explain empty states and offer a next action where useful.
Errors should describe what failed and provide retry or recovery when the
operation supports it. Show progress for long-running actions and prevent
ambiguous duplicate submissions. Confirm destructive actions and make their
consequences clear.

Check meaningful UI changes in both Latte and Mocha, at narrow and wide
viewports, and with keyboard navigation. Use actual project breakpoints rather
than inventing new ones. The stylesheet currently includes mobile behavior at
767px and 576px and wider layout changes at 1200px and 1400px; verify the
relevant boundaries in CSS when changing layout.

## Do and don't

- **Do** reuse existing tokens, shared components, and interaction patterns.
- **Do** check contrast and focus visibility in both themes and component
  states.
- **Do** keep the mobile sidebar, controls, tables, and dialogs usable without
  page-level horizontal overflow.
- **Do** keep `services/web/ui/` and the mirrored `html/` assets consistent.
- **Don't** use Bootstrap default colors, arbitrary raw palette values, or
  pure black/white as replacements for theme tokens.
- **Don't** add Tailwind-specific classes, invented fonts, frosted-glass
  headers, gradients, or components absent from the application as generic
  guidance; this UI uses its existing CSS and Bootstrap-based styles.
- **Don't** remove keyboard, validation, event, modal, or theme behavior while
  restyling a component.
- **Don't** translate or rewrite user-supplied content automatically.

## UI change review

Before completing a UI change:

- [ ] Latte and Mocha use the correct semantic tokens and readable contrast.
- [ ] Focus, hover, disabled, validation, and status states remain distinguishable.
- [ ] Keyboard and screen-reader semantics are preserved, including custom selects.
- [ ] Narrow and wide layouts work without page-level horizontal overflow.
- [ ] Loading, empty, error, success, and destructive-action behavior remains clear where relevant.
- [ ] UI text is English; user-entered content is preserved.
- [ ] Generated theme output and mirrored assets are current (`python3 scripts/build_podsync_theme.py --check`).
- [ ] The checks required by `docs/dev/WORKFLOW.md` and `AGENTS.md` have been followed.
