---
name: Nimbus Cloud Interface
colors:
  surface: '#10131a'
  surface-dim: '#10131a'
  surface-bright: '#363941'
  surface-container-lowest: '#0b0e15'
  surface-container-low: '#191b23'
  surface-container: '#1d1f27'
  surface-container-high: '#272a32'
  surface-container-highest: '#32353d'
  on-surface: '#e1e2ec'
  on-surface-variant: '#bcc9cd'
  inverse-surface: '#e1e2ec'
  inverse-on-surface: '#2d3038'
  outline: '#869397'
  outline-variant: '#3d494c'
  surface-tint: '#4cd7f6'
  primary: '#4cd7f6'
  on-primary: '#003640'
  primary-container: '#06b6d4'
  on-primary-container: '#00424f'
  inverse-primary: '#00687a'
  secondary: '#d0bcff'
  on-secondary: '#3c0091'
  secondary-container: '#571bc1'
  on-secondary-container: '#c4abff'
  tertiary: '#4edea3'
  on-tertiary: '#003824'
  tertiary-container: '#1bbd85'
  on-tertiary-container: '#00452e'
  error: '#ffb4ab'
  on-error: '#690005'
  error-container: '#93000a'
  on-error-container: '#ffdad6'
  primary-fixed: '#acedff'
  primary-fixed-dim: '#4cd7f6'
  on-primary-fixed: '#001f26'
  on-primary-fixed-variant: '#004e5c'
  secondary-fixed: '#e9ddff'
  secondary-fixed-dim: '#d0bcff'
  on-secondary-fixed: '#23005c'
  on-secondary-fixed-variant: '#5516be'
  tertiary-fixed: '#6ffbbe'
  tertiary-fixed-dim: '#4edea3'
  on-tertiary-fixed: '#002113'
  on-tertiary-fixed-variant: '#005236'
  background: '#10131a'
  on-background: '#e1e2ec'
  surface-variant: '#32353d'
typography:
  display-lg:
    fontFamily: Plus Jakarta Sans
    fontSize: 3.5rem
    fontWeight: '700'
    lineHeight: 4rem
    letterSpacing: -0.03em
  display-lg-mobile:
    fontFamily: Plus Jakarta Sans
    fontSize: 2.25rem
    fontWeight: '700'
    lineHeight: 2.75rem
    letterSpacing: -0.02em
  headline-xl:
    fontFamily: Plus Jakarta Sans
    fontSize: 2.25rem
    fontWeight: '600'
    lineHeight: 2.75rem
    letterSpacing: -0.02em
  headline-xl-mobile:
    fontFamily: Plus Jakarta Sans
    fontSize: 1.75rem
    fontWeight: '600'
    lineHeight: 2.25rem
    letterSpacing: -0.01em
  headline-md:
    fontFamily: Plus Jakarta Sans
    fontSize: 1.5rem
    fontWeight: '600'
    lineHeight: 2rem
    letterSpacing: -0.01em
  title-sm:
    fontFamily: Inter
    fontSize: 1.125rem
    fontWeight: '500'
    lineHeight: 1.625rem
  body-md:
    fontFamily: Inter
    fontSize: 0.9375rem
    fontWeight: '400'
    lineHeight: 1.5rem
  body-sm:
    fontFamily: Inter
    fontSize: 0.8125rem
    fontWeight: '400'
    lineHeight: 1.25rem
  code-md:
    fontFamily: JetBrains Mono
    fontSize: 0.875rem
    fontWeight: '400'
    lineHeight: 1.5rem
    letterSpacing: -0.01em
  code-sm:
    fontFamily: JetBrains Mono
    fontSize: 0.75rem
    fontWeight: '400'
    lineHeight: 1.25rem
  label-caps:
    fontFamily: JetBrains Mono
    fontSize: 0.6875rem
    fontWeight: '600'
    lineHeight: 1rem
    letterSpacing: 0.08em
rounded:
  sm: 0.125rem
  DEFAULT: 0.25rem
  md: 0.375rem
  lg: 0.5rem
  xl: 0.75rem
  full: 9999px
spacing:
  gutter: 1rem
  gutter-desktop: 1.5rem
  margin: 1rem
  margin-tablet: 1.5rem
  margin-desktop: 2.5rem
  space-xs: 0.25rem
  space-sm: 0.5rem
  space-md: 0.75rem
  space-lg: 1.25rem
  space-xl: 2rem
---

## Brand & Style

This design system targets infrastructure architects, platform engineers, and systems developers who require instant comprehension, high data density, and seamless execution. The aesthetic communicates deterministic precision, computational depth, and modern technical refinement.

The visual direction merges **Technical Minimalism** with **Atmospheric Glassmorphism**:
- **Atmosphere:** Deep obsidian baselines punctured by targeted chromatic pulses (cyan, violet, emerald), evoking an active mainframe engine running locally in virtualized isolation.
- **Surfaces:** Layered dark-matter materials using translucent backdrops, calibrated border highlights, and micro-grid scaffolding rather than flat opacity.
- **Emotion:** Absolute stability, low friction, computational power, and refined developer ergonomics.

## Colors

The palette leverages an ultra-deep technical dark spectrum designed to minimize eye fatigue during high-focus operations while maintaining strict accessibility metrics (WCAG AAA for primary text, AA for functional highlights).

- **Primary (`#06B6D4` - Cyan Glow):** Used for focal telemetry highlights, primary interactive triggers, active breadcrumbs, and command line active states.
- **Secondary (`#8B5CF6` - Synthesized Violet):** Identifies emulated cloud constructs, synthetic partitions, and advanced virtualization pipelines.
- **Tertiary (`#10B981` - Engine Emerald):** Exclusively signifies healthy nodes, valid configurations, synchronized clusters, and successful test suites.
- **Neutral Core (`#0A0D14` - Deep Slate Canvas):** Root-level surface. Paired with obsidian `#111622` for containers and `#1E293B` for structural borders and grid matrices.
- **Text Tiers:** High-emphasis data uses `#F8FAFC`, mid-tier metadata uses `#94A3B8`, and structural or disabled strings utilize `#475569`.

## Typography

Typography establishes strict hierarchical order between human-readable interfaces and synthetic machine output:

- **Structural Display & Navigation:** `Plus Jakarta Sans` delivers geometric authority without geometric stiffness, bringing modern balance to top-level architecture views and section headers.
- **Operational Interface:** `Inter` handles dense dashboards, telemetry forms, and tabular documentation with optical clarity.
- **Machine & Syntax Context:** `JetBrains Mono` governs status badges, terminal outputs, query streams, IP/port allocations, and JSON trees, enforcing fixed-width alignment and zero-ambiguity character differentiation.

## Layout & Spacing

This design system uses a strict **12-column fluid-responsive grid** anchored on an internal 4px baseline rhythm:

- **Desktop (≥ 1280px):** 12 columns, 1.5rem gutters, 2.5rem outer canvas margins. Maximizes horizontal space for parallel inspection panes, split-terminal layouts, and real-time network graphs.
- **Tablet (768px - 1279px):** 8 columns, 1rem gutters, 1.5rem outer canvas margins. Telemetry panels stack or convert into multi-tab switchers.
- **Mobile (< 768px):** 4 columns, 1rem gutters, 1rem canvas margins. Non-essential infrastructure diagrams collapse into interactive bottom sheets; terminals compress to single-column streams.
- **Component Rhythms:** Internal padding must use `space-xs` and `space-sm` for dense toolbars/code chips, `space-md` for standard forms, and `space-lg` to `space-xl` for large visual cards.

## Elevation & Depth

Visual depth is achieved through **Material Density & Luminous Stratification** rather than standard drop shadows:

1. **Canvas Base (`#0A0D14`):** Features an optional ultra-subtle technical grid backdrop (`rgba(30, 41, 59, 0.35)` 1px stroke at 24px intervals).
2. **Standard Panels & Cards:** Layered atop the canvas via `#111622` with a 1px border stroke of `#1E293B`.
3. **Elevated Overlays & Modals:** Rendered with backdrop-filtered glassmorphism (`background: rgba(17, 22, 34, 0.85); backdrop-filter: blur(12px)`), bounded by top-light highlights using directional borders (`border-top: 1px solid rgba(255, 255, 255, 0.12); border-bottom: 1px solid rgba(30, 41, 59, 0.8)`).
4. **Active Luminescence:** Elevated interactive objects generate diffused glow states using soft, chromatic drop filters (e.g., `box-shadow: 0 0 20px -5px rgba(6, 182, 212, 0.25)` for active instances or focus rings).

## Shapes

The interface implements a **Soft-Technical (`roundedness: 1`)** geometry:
- Core interactive components (inputs, list items, buttons, terminal viewports) utilize `0.25rem` (4px) radii. This maintains sharp, engineered edges characteristic of command-line interfaces.
- Standard modules and visualization cards employ `rounded-lg` (`0.5rem` / 8px).
- Modals, flyout trays, and large preview canvas surfaces use `rounded-xl` (`0.75rem` / 12px).
- Badges and status pills use a full circular radius for instant visual distinction from structured blocks.

## Components

### Buttons
- **Primary:** High-saturation Cyan background (`#06B6D4`), dark slate text (`#080B11`), medium weight (`600`). On hover, emits a subtle cyan peripheral glow with no layout shift.
- **Secondary:** Semi-transparent obsidian fill (`rgba(17, 22, 34, 0.8)`), solid `#1E293B` stroke, `#F8FAFC` text. Border transitions to `#06B6D4` on hover.
- **Ghost / Terminal Action:** Borderless, mono-styled text (`#94A3B8`), shifting to `#06B6D4` with a subtle background wash of `rgba(6, 182, 212, 0.08)` on focus.

### Status Badges & Glow Chips
- Displayed exclusively in `label-caps` typography (`JetBrains Mono`).
- Features a semi-translucent background (`rgba(x, x, x, 0.12)`), matched with a solid 1px hairline border and an animated or static 6px core status dot (e.g., `#10B981` for active clusters with an ambient pulse ring).

### Input Fields & Command Prompts
- Background: `#111622` with `#1E293B` border.
- Leading prefix contains persistent terminal icons or directory roots styled in muted cyan.
- Focused state eliminates generic native rings, applying a 1px solid `#06B6D4` border and an inner subtle cyan tint.
- Monospace font (`JetBrains Mono`) for all parameter entry, IP masks, and script injection fields.

### Checkboxes & Radios
- Sharp, compact footprint (16x16px).
- Inactive state: `#111622` background with 1px `#1E293B` border.
- Selected state: Cyan `#06B6D4` fill with dark contrasting checkmark/pip, reinforced by a micro cyan glow halo.

### Cards & Telemetry Containers
- Flat obsidian fill with top-edge specular illumination (`1px` linear gradient from `rgba(255, 255, 255, 0.1)` to transparent).
- Structured header zones separated by a hairline divider (`#1E293B`), reserving top-right space for mono status tags or resource graphs.

### Terminal & Code Blocks
- Deepest layer (`#080B11`), internal 12px padding, syntax highlighting powered by cyan (commands/keys), violet (operators/arguments), and emerald (strings/values).
- Integrated copy triggers, line numbers fixed in `#475569`, and an active blinking block cursor.