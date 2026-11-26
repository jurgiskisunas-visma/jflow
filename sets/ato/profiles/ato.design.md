# ATO design notes

For `j-the-designer` and for anyone who builds a screen. Researched 2026-11-26 from the installed package and the design system's repository; the full research with file and line evidence was written to the planning root at `personal/jflow-deepen/notes/spiris-design-system.md`. Correct a line here when it turns out wrong.

## The system

- Spiris Design System, package `@visma-spcs-registry/designsystem`, CSS and SVG only, version 2.7 (2.7.2 on Core's master on 2026-11-26). Check `Core.WebApp/package.json` before relying on the patch number.
- Core compiles it from SCSS, light mode only (`Core.WebApp/ClientApp/content/scss/spiris-brand-2026.scss`), with two ATO changes: a 24-column grid and a 13 px body. Recon, Taxation and TNA have no copy of their own; they get Core's compiled `site-spiris.css` at run time. AdminTool is on the old VUD library and is not covered here.
- Documentation to read, in this order:
  1. `node_modules/@visma-spcs-registry/designsystem/dist/docs/*.md` in Core.WebApp: one file per component with "Use when", "Best practices" and "Accessibility", plus `design-tokens.md`, `helper-classes.md`, `typography.md`. This is the version that is installed.
  2. `DEPRECATIONS.md` and `MIGRATION_GUIDE.md` in the same package.
  3. The site: `https://designsystem.spiris.se/docs/2.7/development/documentation/docs/<page>/`. It sits behind a company login, so a plain fetch fails; use the human's browser. The `3.0` pages describe a later version: 3.0 removes things and adds almost nothing, so anything found only there is not available.
- For a prototype, link `node_modules/@visma-spcs-registry/designsystem/dist/css/spiris.min.css` from the HTML file and set `body { font-size: 13px }`.
- Live examples of the components in ATO's own markup: `Taxation.WebApp/ClientApp/src/lib/examples`. Shared Angular pieces (alert, status block, status label, tooltip and popup directives): `Core.WebApp/ClientApp/vendor/ato-shared`.

## The rules the system states

- Tokens through `var()`, semantic before primitive (`--text-primary`, not a colour ramp value). No hard-coded value where a token exists.
- One primary button per view, about three secondary at most, tertiary for cancel and back, the strongest action on the right. Labels are verbs, two or three words, not "OK".
- Toast for a brief confirmation; modal when a decision is needed; drawer for supporting detail, one at a time; alert when the user should change course.
- Tables: text left, numbers right, row height by density.
- WCAG 2.1 AA; a target of at least 40 by 40 px.
- The system has no page on principles, motion, tone of voice or page patterns. Do not quote one.

## Not for new screens

Removed in 3.0, so every use is future rework: `.vismaicon` (use `.spirisicon`), native `<select>` styling (use the dropdown field), `.btn-default` (use `.btn-secondary` or `.btn-tertiary`), `.btn-link` as a button, `.btn-lg`, `.btn-toolbar`, `.nav-tabs-legacy` (bare `.nav-tabs` is the current underline design), `.nav-pills-primary`, `.switch-lg`, `.panel-group`, cards list, segment controls, the horizontal loading bar, pictograms, tooltip-style validation (use `.help-block` with `.has-error`), the two-digit colour scale and ATO's own `--spcs-*` variables.

Only in 3.0, so not available: `.btn-icon-on-color`, the new date picker states, the Sass `@use` API. Dark mode is not available: Core compiles the light bundle only.

## Room for `system-bold`

Shipped in 2.7 and almost unused in ATO's templates:

- Elevation: `--shadow-10` to `--shadow-40`, helpers `.shadow-10` to `.shadow-50`.
- Radius up to 24 px, 32 px and pill (`--radius-xl`, `--radius-xxl`, `--radius-xxxl`).
- Soft surfaces for status and highlight: `--surface-highlight-soft`, `--surface-selected-soft`, `--surface-success-soft`, `--surface-warning-soft`, `--surface-error-soft`, and their `-strong` pairs.
- Accent ramps beside the purple primary: coral secondary, blue, green, yellow.
- The Spiris display typeface (`--font-family-spiris`) and sizes up to 40 px; ATO headings are nearly all one size today.
- Ten hero illustrations and the card with an illustration slot (`.card`, `.card-illustration`).
- Components: drawer with backdrop, stepper, progress circle, progress bar, toast with a loading state, segmented button group, chips, label badge with icon, breadcrumbs, accordion.
- CSS grid helpers and `gap-*` in place of `row` and `col-*` nesting.
- Chart colour schemes (`--scheme-a` to `--scheme-g`, `--chart-*`). The library has no chart component.
- Density heights 24, 32, 40 and 48 px exist as tokens; no library rule reads them, so they are applied by hand.

The system has no motion tokens, no reduced-motion handling, no empty state and no skeleton. These are the app's to design, from the system's tokens. Its own components move at about 0.12 s for hover and 0.2 to 0.3 s for panels and the drawer.
