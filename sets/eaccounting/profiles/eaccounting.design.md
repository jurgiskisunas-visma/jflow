# eAccounting design notes

For `j-the-designer` and for anyone who builds a screen. Researched 2026-11-26 from the installed package and the design system's repository; the full research was written to the planning root at `personal/jflow-deepen/notes/spiris-design-system.md`. Less was checked here than for ATO: class usage in eAccounting was not counted. Correct a line when it turns out wrong.

## The system

- Spiris Design System, package `@visma-spcs-registry/designsystem`, CSS and SVG only. The versions differ by area on master (2026-11-26): `Visma.eEkonomi.Web` is on 2.7.2; `Visma.eEkonomi.React.Components` and `Visma.eEkonomi.Web.Admintool` are on 3.0.1. Read the `package.json` of the area the screen lives in before designing, and say in `design.md` which version you designed for.
- The stack is React 19 with a legacy Knockout area. The Knockout area is a different styling world (see the repo's `CLAUDE.md`); find out which area the screen belongs to first.
- Web links the pre-built `dist/css/spiris.min.css`. For a prototype, link the same file from `node_modules`.
- Use the team's React components before raw markup: `@visma-spcs-registry/react-common-components`, source in `Visma.eEkonomi.React.Components/src/components` (over 40 components, with charts, drawer, stepper, wizard and segment control, and a Storybook playground).
- Documentation to read: `node_modules/@visma-spcs-registry/designsystem/dist/docs/*.md` for the installed version, then `DEPRECATIONS.md` and `MIGRATION_GUIDE.md`. The site `https://designsystem.spiris.se/docs/<2.7 or 3.0>/development/documentation/docs/<page>/` sits behind a company login; use the human's browser.

## The rules the system states

The same as for ATO: tokens through `var()`, semantic before primitive; one primary button per view; toast, modal, drawer and alert each for their own case; tables with text left and numbers right; WCAG 2.1 AA. The system has no page on principles, motion, tone of voice or page patterns.

## Not for new screens

Everything 3.0 removed, in every area, because the 2.7 areas will follow: `.vismaicon`, native `<select>` styling, `.btn-default`, `.btn-link` as a button, `.btn-lg`, `.nav-tabs-legacy`, cards list, segment controls, the horizontal loading bar, pictograms, tooltip-style validation, the two-digit colour scale. In a 2.7 area, nothing that exists only in 3.0 (`.btn-icon-on-color`, the new date picker states). Dark mode exists only as an unreviewed preview stylesheet: not for product screens unless the human says so.

## Room for `system-bold`

What the system ships: elevation `--shadow-10` to `--shadow-40`; radius up to 32 px and pill; soft status and highlight surfaces (`--surface-*-soft`); the coral, blue, green and yellow ramps beside the purple primary; the Spiris display typeface and sizes up to 40 px; hero illustrations and the illustration card; drawer, stepper, progress circle, segmented button group, chips; chart colour schemes, which the React library's charts can use. How much of this eAccounting already uses was not measured: look at the neighbouring screens first.

The system has no motion tokens, no reduced-motion handling, no empty state and no skeleton. These are the app's to design, from the system's tokens.
