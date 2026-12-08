# Crychic Guidelines

## UI & Design

### Principles
- Follow the [GNOME HIG](https://developer.gnome.org/hig/) and the Libadwaita visual language. Crychic is Go + nsgo, not GTK: Adw names (`AdwHeaderBar`, `AdwClamp`, `.boxed-list`, `AdwPreferencesGroup`, `AdwEntryRow`, `AdwActionRow`, `.pill`, `AdwStatusPage`, `AdwToast`) are visual references, not APIs.
- **Obvious and predictable**: the user always knows where they are, what an action does, and whether it is running.
- **Structure over prose**: convey meaning through layout, hierarchy, and affordance, not explanatory text (e.g. render `@user : [example.org]` as a badge instead of explaining homeservers).
- **No redundant cues**: never restate what structure already shows (no header repeating the page title, no placeholder repeating its label, no tooltip repeating visible text, no caption explaining an obvious icon).
- **Clickable if it looks clickable**: any element that looks interactive or references another entity (reply preview, message bar, avatar, badge) responds to clicks.
- **Adaptive**: works from phone width to large desktop at any DPI. Use clamped/fluid widths, collapsible split panes, and mobile navigation, never rigid fixed widths.
- **Native and calm**: matte surfaces, crisp hierarchy, clear tooltips and labels, no decoration. Never look like a flashy web frontend.
- **IRC-style message list**: show the user's own avatar on their messages. No right-aligned bubbles or other Telegram conventions.
- **Responsive**: no perceptible input latency; animations and scrolling never drop frames.

### Hard rules
- **No tinted icon boxes**: never wrap icons, buttons, badges, or file glyphs in accent-tinted or accent-bordered boxes.
  - Default: `.flat` controls (transparent idle, `HoverBG` hover, `ActiveBG` selected, no colored border) with monochrome symbolic icons (`Text` / `Subtext1`).
  - When a container is required (attachment cards, upload chips, download rows, circular buttons): neutral `HoverBG` / `Surface0`, no border, monochrome icon.
  - Accent only for: one solid `.suggested-action` per view (`AccentFG`, no border), `ProgressRing`, focus rings, links, selection/unread indicators.
- No em dashes (`—`) in user-facing text.
- No libraries, frameworks, databases, or implementation details in user-facing text.
- **Zero layout shift**: show loading in place (e.g. a spinner replacing a trailing chevron); reserve space for inline errors.
- **User input wins**: async updates (loading, pagination, incoming messages, read-position restore, auto-follow, focus changes) never override scrolling, dragging, reading, selecting, or typing. User input cancels conflicting automatic transitions.
- **Stable scrolling**: never jump or stutter while loading. In virtualized lists: no `core.Dynamic` around rows, memoized data sources with fine-grained cell bindings, stable row keys, `OnLoadMoreAtStart` for older history.

## Engineering & Repository
- `refs/` is read-only reference; never import or depend on it.
- Managed with Nix flakes (`flake.nix`) and direnv (`.envrc`).
- License: AGPL-3.0-or-later.
- One feature or fix per commit. Fold fixes to unpushed commits into that commit (amend/rebase).
- Do not commit documentation unless asked.
- If a design decision or click behavior is unclear, ask the user first.
