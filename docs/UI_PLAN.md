# Flame 3 — UI/UX rework (Apple HIG)

Every change below has a reason, and each reason points to its evidence. Evidence keys:

- **HIG-x**: Apple Human Interface Guidelines page x (developer.apple.com/design/human-interface-guidelines/x)
- **W25-219 / W25-356**: WWDC25 sessions on Liquid Glass and on the new design system
- **NNg-x**: Nielsen Norman Group articles (icon-usability, recognition-and-recall, fitts-law)
- **#n**: pawelmalak/flame GitHub issues
- **WCAG x**: the W3C success criterion x

Things we cannot use, and why:

- **SF Pro and SF Symbols:** their licenses forbid web use (Apple developer forums).
- **Apple's system colors:** only as reference values. HIG-color says not to hard-code them, so every color is derived from the theme with `color-mix()`.

## 1. Principles (ranked by user impact)

1. **Search is the primary action.** It sits where the thumb reaches, searches as you type, and its placeholder names what is searchable. Source: HIG-searching, HIG-search-fields.
2. **44 px targets with visible labels.** The whole tile is clickable. Sources: HIG-accessibility, NNg-icon-usability, NNg-fitts-law.
3. **Follow the system appearance by default.** Light and dark come from the OS, never a plain inversion. Text contrast is at least 4.5:1. Sources: HIG-dark-mode, HIG-color.
4. **Glass belongs to the controls layer only.** The toolbar, search capsule, edit bar and sheets are glass; tiles and lists are flat. Each has an opaque fallback. Sources: HIG-materials, W25-219.
5. **Concentric corners and capsule controls.** Inner radius = outer radius − padding. Buttons and fields are capsules. Source: W25-356.
6. **System type scale.** System font, sentence case, never below 11 px, and it reflows at 200 % zoom. Source: HIG-typography.
7. **Explicit, reversible edit mode.** Done, undo, and alternatives to dragging. Sources: HIG-drag-and-drop, WCAG 2.5.7.
8. **Brief, interruptible motion.** Movement turns into fades with Reduce Motion, and hover never moves things. Sources: HIG-motion, HIG-accessibility.
9. **Few settings.** Options for a task live in the view they affect. Source: HIG-settings.
10. **Glanceable widgets.** One idea each and no real-time ticking. Source: HIG-widgets.

## 2. Visual system

**Typography (HIG-typography)**

- Font stack: `system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI Variable", "Segoe UI", Roboto, sans-serif`. This gives SF on Apple devices, Segoe on Windows and Roboto on Android.
- The Roboto webfont (63 KB) is removed, because the system font is what makes the page feel native on each platform.
- Text tokens in rem, using the HIG "Large" sizes:

| Token | Use | Size / weight |
|---|---|---|
| `--t-large` | greeting | 34 / 700 |
| `--t-title2` | section titles | 22 / 700 |
| `--t-headline` | tile names, category titles | 17 / 600 |
| `--t-body` | body text, bookmark rows | 17 / 400 |
| `--t-sub` | date line, search | 15 / 400 |
| `--t-foot` | descriptions, captions | 13 / 400 |

- Sentence case everywhere. The classic all-caps style is not Apple's and reads more slowly.

**Color (HIG-color, HIG-dark-mode)**

- New built-in theme **Automatic**, the default for new installs. It follows `prefers-color-scheme` through `light-dark()`:

| Mode | Background | Grouped surfaces | Labels | Accent |
|---|---|---|---|---|
| Dark | true black | elevated grey | white | system blue |
| Light | grouped grey | white | black | system blue |

- The 16 classic themes stay. They set background, label and accent; surfaces, separators and secondary labels are derived from them.
- Label levels: primary; secondary = label at 60 %; tertiary = label at 30 %; separator = label at 15 %. Under `prefers-contrast: more` these steps are raised.
- Accent is used only on interactive elements, such as links, Done and the search caret. It is not used for descriptions; these move from accent to the secondary label color (HIG-color: "don't reuse the accent for non-interactive text").

**Shape (W25-356)**

- Radius tokens:

| Token | Element | Radius |
|---|---|---|
| `--r-xl` | grouped container | 26 px |
| `--r-tile` | tile highlight | 26 − 10 padding = 16 px |
| `--r-ico` | icon plate | 10 px |

- Capsules: buttons, the search field and toolbar groups.
- `corner-shape: squircle` is applied behind `@supports`, for continuous corners in Chromium.

**Material (HIG-materials, W25-219)**

- The `.glass` recipe: translucent fill plus `backdrop-filter: blur(20px) saturate(180%)`.
- An `@supports not` fallback and a `prefers-reduced-transparency` fallback both give an opaque fill.
- With `prefers-contrast: more`, glass gets a hairline border.
- Glass is used only on the toolbar, the search capsule, the edit bar and sheets. These are a few fixed elements, which keeps scrolling fast on low-end Android.

**Motion (HIG-motion, HIG-accessibility)**

- Hover is a flat tinted frame with no movement, as the user already chose.
- Sheets use a spring with `linear()`. Under reduced motion, every movement becomes an opacity fade.

## 3. Home page

**Header (HIG-layout, HIG-widgets)**

- Leading: the date line (`--t-sub`, secondary), then the greeting (`--t-large`).
- The clock shows HH:MM. HIG-widgets advises against real-time ticking, so seconds are dropped.

**Toolbar (HIG-toolbars)**

- A trailing glass capsule, fixed at top-right and respecting safe areas, with icon buttons for Edit and Settings. Both are 44 px and labelled.
- It replaces the faded bottom-left gear: the gear was easy to miss and sat under the user's thumb, over list items on phones.
- Settings is visible only when logged in. Edit opens the login sheet otherwise.

**Search (HIG-searching, HIG-search-fields)**

- Capsule field. The placeholder reads "Search apps, bookmarks or the web".
- **Search as you type.** Any text filters apps and bookmarks live; today this only happens with the `/l` prefix.
- The first local match is visibly highlighted with an "↵ Open" hint. Enter opens it. With no local match, Enter searches the web with the default provider, as Flame 2 did.
- `/prefix query` still forces a provider.
- This is Spotlight's model. It is visible, so it never surprises.
- Phones: a floating glass capsule at the bottom (thumb zone), as today.

**Applications (NNg-icon-usability, NNg-fitts-law, HIG-collections)**

- One grouped container (`--r-xl`, grouped surface color) holding a grid of tiles. Rows and frames are all the same size, as the user requested.
- Each tile:
  - icon on a tinted plate (accent at 14 %, `--r-ico`, 40 px), like iOS app icons;
  - name in `--t-headline`;
  - description in `--t-foot`, secondary label color, at most 2 lines.
- Hover and focus: a flat tinted frame, no border, no movement.
- The section title is `--t-title2` in sentence case.
- Section titles can be renamed: an optional `title` on each layout section, editable from the edit-mode section bar. Requested in #339 and cheap to add.

**Bookmarks (HIG-lists-and-tables)**

- Each category is an inset grouped list card: a Headline title, then 44 px rows with an icon and name, separated by inset separators.
- Cards flow in columns that follow the section's Columns value.
- Phones: cards stack, and a collapse chevron sits in the title row.

**Empty state (HIG-onboarding)**

- With no apps and no bookmarks: a short hint and an "Add app" button. No wizard.

**Discovered apps:** a small "Docker" or "Kubernetes" caption on the tile, so the source is clear.

## 4. Edit mode (HIG-drag-and-drop, HIG-collections, WCAG 2.5.7)

**Entering**

- The Edit button, or `E` on the keyboard. The plan in §5 promised `E` and it was missing.
- The toolbar becomes the edit bar: a glass capsule with Done (prominent, accent), Add, Sort A→Z, Settings and Log out.

**Tiles in edit mode**

- A small grip and a "⋯" button.
- "⋯" opens a menu with Edit, Hide/Show, Move earlier, Move later and Delete. Delete is red and last.
- The menu is the single-pointer alternative to dragging that WCAG 2.5.7 requires. It also replaces the separate pencil and eye buttons that cluttered tiles.

**Dragging (behaviour kept)**

- The lifted translucent clone, the insertion animation, edge auto-scroll and Alt+Arrow all stay.
- An `aria-live` region now announces "moved to 3 of 12".
- On cancel, the item snaps back.

**Sheets (HIG-sheets)**

- Header: Cancel (leading), title, Save (trailing, prominent).
- Body: grouped inset form rows. Delete is a red row at the bottom and asks for confirmation.
- Phones: a bottom sheet with a grabber. Desktop: a centred dialog.
- Closing with unsaved changes asks for confirmation.

**Visual cue:** a subtle jiggle on tiles while editing, only under `prefers-reduced-motion: no-preference`. Under reduce, a dashed outline replaces it.

## 5. Settings page (HIG-settings, HIG-toggles, HIG-segmented-controls)

**Layout**

- Desktop: a sidebar list of sections, with the content on the right.
- Phone: the section list, and each section pushes as its own page.
- Both are built with anchors and `:target`. No extra JS.

**Content**

- Grouped inset rows. Booleans are iOS-style switches (pure CSS on checkboxes, with `role=switch`).
- Small enum choices use segmented controls.
- A theme gallery of swatch cards with Automatic first.

**Moved out of Settings:** "hide apps", "hide categories" and section visibility are already handled in edit mode. They stay in settings for now, under "Sections", and the plan notes them as candidates to remove later.

## 6. Out of scope (named, not done)

| Item | Why not now |
|---|---|
| App groups/categories (#142) | Top user request, but a data-model change. Ask the user first. |
| Status dots / health checks | A server feature, not UI. |
| Switching from MDI to a stroke icon set | Breaks stored icon names. The tinted plate already unifies the look. |
| Multi-user | Not requested. |
| Custom context menu on links in view mode | It would hijack the browser's own menu. |

## 7. Budgets and verification

**Budgets**

- `app.css` ≤ 8 KB gz.
- View JS ≤ 5 KB gz.
- `edit.css` ≤ 6 KB gz; `edit.js` ≤ 15 KB gz.
- Fonts: 0 bytes, since the Roboto webfont is removed.

**Checks**

- Desktop at 1440 px and phone at 375 px.
- Automatic theme in light and dark, plus tron, paper and pumpkin.
- Keyboard-only pass covering search, edit mode, menus and sheets.
- Reduced motion and reduced transparency emulated.
- 200 % zoom reflow.
- `go test ./...` and the budget tests.

Note: the weather widget was removed; ignore any weather references above.
