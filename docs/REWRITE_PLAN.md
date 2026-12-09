# Flame 3 — ground-up rewrite plan

Status: approved direction, 2026-12-09. Decisions are in §11.

## 1. Goals and budgets

| Metric | Flame 2.4 today | Target (measured in CI) |
|---|---|---|
| Docker image (compressed, amd64) | ~100+ MB (node:20-alpine + node_modules) | **≤ 12 MB** |
| Runtime dependencies | 14 server npm deps, 27 client npm deps | **0** (Go stdlib only) |
| Build toolchain | Node + python3/make/g++ (sqlite3 native build) | **Go only** |
| Idle RSS | Node, ~60–100 MB | **≤ 20 MB** |
| JS shipped, view mode | React + Redux + full `@mdi/js` | **≤ 5 KB gz** |
| CSS shipped | ~870 lines CSS modules + Roboto webfont | **≤ 8 KB gz**, system font |
| First paint on LAN | SPA boot, then API fetches | **1 HTML response, no blocking fetches** |
| Architectures | amd64, arm64, armv7 | same, from one `buildx` command |

**Phase 0 measurements (2026-12-09, Go 1.27.5, before the UI):**
- **Stripped binary:** 10.1 MiB on amd64, 9.4 MiB on arm64, 9.9 MiB on armv7.
- **MDI icon set:** 7,447 icons, 771 KiB gzipped. It adds 0.81 MiB to the binary and 3.5 MB of heap once loaded.
- **Compressed `scratch` image:** 4.2 MB on amd64, 3.8 MB on arm64, 4.1 MB on armv7.
- **Idle RSS:** 8.2 MiB.

All budgets hold.

**Final measurements (full UI, 2026-12-09):**
- **Compressed main image:** 5.3 MB on amd64, 4.9 MB on arm64, 5.2 MB on armv7.
- **Compressed `:migrate` image:** 3.2–3.4 MB.
- **Home page:** 3.7 KB gzipped, served in about 20 ms.
- **Gzipped assets:**

  | Asset | Size |
  |---|---|
  | View JS | 1.5 KB |
  | `app.css` | 2.7 KB |
  | `edit.js` (lazy) | 9.5 KB |
  | `settings.js` | 3.7 KB |
  | `edit.css` | 3.7 KB |
- **RSS:** about 20 MiB after the page, weather and icon set have loaded.
- **Code size:** 5,900 lines of Go/JS/CSS/HTML replace about 50,000 lines of Node/React (including the lockfile).

The reference points are Homer (static files, ~7 MB image) and Glance (a single Go binary, ~10 MB). Homepage is 93 MB, Dashy 124 MB and Homarr 219 MB (GHCR manifests, 2026-12-09). Flame 3 should be in the first group **and** keep a GUI editor, which neither Homer nor Glance has.

## 2. Stack decision

| Layer | Choice | Why | Rejected |
|---|---|---|---|
| Server | **Go 1.26+, stdlib `net/http`** (method + wildcard routing, Go 1.22+) | Static binary of ~6–10 MB, ~10 MB RSS, `GOARCH=arm GOARM=7 CGO_ENABLED=0` cross-builds from any host. Glance proves the model. | Rust: ~3–5 MB smaller, but slow builds, armv7 cross-C pain and a higher contributor barrier. Bun/Deno: 50–100 MB compiled binaries. Zig: no ecosystem. |
| Storage | **One JSON file** `data/flame.json`, held in memory under a mutex, saved by write-tmp → fsync → rename | Hundreds of rows, under 1 MB. Zero deps, human-readable, `cp` is a backup, export/import is free. | SQLite via `modernc.org/sqlite` adds ~4.5 MB to the binary for no benefit at this size. It is used only by the migrator (§9). |
| HTML | **Server-rendered `html/template`**, embedded with `embed` | The home page is one response with data inlined, and needs no JS to display. Templates are the single renderer: no duplicate card markup in JS. | A full SPA would need a blocking JS boot and a second renderer. |
| JS | **Vanilla ES modules, no framework, no bundler** | Interactivity is small: search prefixes, clock, drag-and-drop reorder, `<dialog>` forms, live theme preview. Modern browsers load ES modules natively, so `node_modules` disappears. Type checking can be added later via `// @ts-check` + JSDoc, as an optional CI step. | Svelte 5 + Vite is the fallback if edit mode outgrows vanilla (see §11, Q1). |
| CSS | **Hand-written modern CSS**: custom properties, nesting, `@layer`, `color-mix()`, container queries, `:has()`, `100dvh`, safe-area insets, View Transitions | Themes are 3 colors; everything else is derived with `color-mix()`. | Tailwind/UnoCSS/Pico: more bytes and a build step. |
| Drag and drop | **Hand-rolled Pointer Events** (~150 lines) with `touch-action: none` on handles, long-press on touch, FLIP animation | Works on iOS and Android. Native HTML5 DnD does not work reliably on iOS touch. | SortableJS (~10 KB) is the fallback if the hand-rolled version misbehaves. gridstack (~30 KB) is not needed (§6). |
| Auth | **`PASSWORD` / `PASSWORD_FILE` env**, compared constant-time; session = **HMAC-SHA256 signed cookie** (`HttpOnly; SameSite=Lax; Secure` behind TLS); in-memory login rate limiter; Origin check on mutating requests | ~60 lines of stdlib. Fixes today's issues: a plain `==` compare and a JWT in `localStorage` that any XSS can steal. | JWT libraries, bcrypt/argon2 (no stored hash is needed: the password comes from the env). |
| Weather | **Open-Meteo** (no API key) + its geocoding API to pick a city | Removes the WeatherAPI key signup. CC BY 4.0, so show an attribution line. | WeatherAPI.com (key required). |
| Live updates | **None.** Weather and discovery are cached server-side; the page refetches on load or focus | No WebSocket library, no long-lived connections through reverse proxies. SSE (~30 lines) can be added later if cross-device refresh is asked for. | `ws` |
| Docker / K8s discovery | **Raw HTTP** over the unix socket (`/containers/json?filters=`) and to the in-cluster API (`/apis/networking.k8s.io/v1/ingresses`, service-account token + CA) | Drops `@kubernetes/client-node` and any Docker SDK. | SDKs |
| Image | **`FROM scratch`**: the binary, CA certs copied from the builder, `time/tzdata` blank-imported (+~450 KB), `USER 65532` | Smallest possible image. | distroless/static (+2 MB), alpine (+5–7 MB) |

**Dependency removal map.** express, multer, axios, dotenv → `net/http`, `mime/multipart`, `os`. sequelize, sqlite3, umzug → JSON store + versioned in-code migrations. jsonwebtoken → HMAC cookie. node-schedule → `time.Ticker`. ws → nothing. docker-secret → the `*_FILE` env convention. @kubernetes/client-node → raw HTTP. react, redux, react-router, react-beautiful-dnd, axios, jwt-decode, skycons-ts, @mdi/react, CRA → templates + vanilla modules. `@mdi/js` → server-side icon resolver (§7).

## 3. Architecture

```
flame (single binary, :5005)
├── GET /            → html/template: header, search, weather, apps, bookmarks (public items only, unless logged in)
├── GET /settings    → html/template: forms (native <form> + <dialog>), progressively enhanced
├── /static/*        → embedded CSS/JS/icons, immutable cache headers, pre-gzipped at build
├── /uploads/*       → data/uploads, served with CSP sandbox + nosniff (SVG uploads must not run script)
├── /api/*           → JSON API, used by edit mode and settings
├── GET /healthz     → for Docker HEALTHCHECK and k8s probes
└── background: weather ticker (15 min), discovery cache (30 s TTL)
data/ (volume, same path /app/data as today)
├── flame.json       → everything: settings, layout, apps, categories, bookmarks, queries, custom themes
├── flame.css        → user CSS (kept as a file so it can be edited directly)
├── uploads/         → icon uploads
├── icons/           → cache of fetched remote icons
└── .secret          → HMAC key (generated on first start; reused if already there)
```

Go layout. A few packages, no framework, no interfaces until a second implementation exists:

```
main.go              config from env, wiring, graceful shutdown
store/               types, load/save, migrations, validation
web/                 handlers, auth, templates/, static/
discover/            docker.go, kubernetes.go, traefik.go (label parsing)
weather/             open-meteo client + WMO code → icon map
icons/               mdi lookup, remote icon cache
cmd/flame-migrate/   Flame 2.x importer (§9)
```

## 4. Data model (`flame.json`)

```jsonc
{
  "version": 1,                         // schema version; migrations are Go funcs keyed by version
  "settings": { /* ported from the 31 keys of initialConfig.json, renamed to camelCase groups (§8) */ },
  "layout": [                           // ordered sections on the home page
    { "id": "header",    "kind": "header",    "span": "full" },
    { "id": "search",    "kind": "search",    "span": "full" },
    { "id": "apps",      "kind": "apps",      "span": "full", "columns": 4 },
    { "id": "bookmarks", "kind": "bookmarks", "span": "full", "columns": 4 }
  ],
  "apps":       [{ "id": "…", "name": "", "url": "", "icon": "mdi:docker", "description": "", "hidden": false, "public": true }],
  "categories": [{ "id": "…", "name": "", "hidden": false, "public": true, "bookmarks": [
                  { "id": "…", "name": "", "url": "", "icon": "", "public": true }] }],
  "queries":    [{ "name": "", "prefix": "", "template": "" }],
  "themes":     [{ "name": "", "background": "", "primary": "", "accent": "" }]
}
```

- **Order is array order.** This drops `orderId` and the `useOrdering` (createdAt/name/orderId) setting. "Sort A→Z" becomes a one-off button in edit mode.
- **`isPinned` becomes `hidden`.** Today, unpinned items only appear on the separate /applications and /bookmarks pages. In Flame 3 there is one page; hidden items appear only in edit mode, greyed out.
- Bookmarks are nested in their category, so moving a bookmark is an array move.
- IDs are short random strings, so discovered (Docker/K8s) apps can never collide with stored ones.
- Validation happens at the API boundary: URL scheme allow-list (`http`, `https`, plus custom schemes the user explicitly allows), length limits, required fields.

## 5. UI/UX

**View mode (default, everyone).** One page, no JS needed to read it.
- Header: greeting + date/time (the clock is the only always-on JS, ~300 B), weather chip.
- Search bar: autofocus (configurable), prefix providers (`/g`, `/yt`, … plus custom ones), local filter of apps/bookmarks as you type, Enter opens the first match.
- Apps: icon cards in a responsive grid; the description shows as a subtitle.
- Bookmark categories: cards in a masonry-like grid (CSS columns or grid + container queries).
- Keyboard: `/` focuses search, arrow keys move between results.

**Edit mode (logged in, pencil button or `e` key).** Loads `edit.js` lazily (~10–15 KB gz target).
- Every card shows a drag handle, ✎ and 👁 (hide) buttons; hidden items fade in.
- Drag to reorder apps, categories, bookmarks (including across categories), and whole sections.
- Each section has a width control (full / half / third on wide screens; always full on phones) and a column-count control.
- `+` tiles at the end of each grid open a `<dialog>` form. Icon field: search box with a live preview (mdi, dashboard-icons, URL or upload).
- Every change is saved immediately via the API, with an Undo toast for the last change (no "Save" button to forget).
- "Done" exits edit mode.

**Settings page.** Grouped forms: General (title, search, behaviour), Appearance (theme gallery with live preview, theme editor with 3 color pickers, custom CSS textarea), Weather (city search via Open-Meteo geocoding, units), Integrations (Docker / Kubernetes toggles and host), Search providers (CRUD), Data (export JSON, import JSON, Flame 2 import instructions), Session (logout).

**Mobile (first-class, not an afterthought).**
- Layout: one column under ~600 px; apps become a 3–4 column icon grid like a phone home screen; categories become collapsible accordions.
- Search sits at the bottom of the screen on phones (thumb reach), above the safe-area inset.
- Edit mode: a visible "Edit" toggle (reliable on iOS), long-press (~350 ms) to pick up, auto-scroll while dragging near edges, forms open as bottom sheets (`<dialog>` styled as a sheet), 44 px tap targets.
- PWA: `manifest.webmanifest` (192/512 + maskable icons, `display: standalone`, `theme_color` from the active theme), plus a ~30-line service worker: cache-first for hashed static assets, network-first for `/` with a fallback to the last cached copy, so the page opens even when the server is down. Caveat: in the EU, iOS opens home-screen web apps as Safari tabs (since 17.4); everything still works, just without standalone chrome.
- `prefers-color-scheme` picks a light/dark default theme pair; `prefers-reduced-motion` disables FLIP and View Transitions.

**Accessibility.** Drag-and-drop always has a keyboard alternative (focus a card, then Alt+↑/↓ or "Move to…" in its menu). Dialogs use native `<dialog>` (focus trap and Esc for free). Colors in custom themes get a contrast warning in the editor.

## 6. Layout model: sections + grid, not free-form

Free-form resizable widgets (gridstack-style, as in Homarr) cost ~30 KB of JS, break on phones and produce messy layouts. Flame 3 uses an **ordered list of sections** placed on a CSS grid with a span per section (full/half/third). On phones every section is full width, in the same order. This covers "easy to arrange" (drag sections, drag items, pick widths) with a fraction of the code, and the layout cannot break on mobile.

## 7. Icons

An icon is a string with a prefix:
- `mdi:name`: Material Design Icons. **Bare names (`docker`, `alert-box-outline`) are read as `mdi:`, so every existing Flame icon keeps working.** The MDI path set is embedded in the binary as one compressed blob and rendered server-side as inline SVG. Phase 0 measures its size (expected ~0.5–1 MB in the binary). If it is too big, embed a common subset and fetch the rest on demand into `data/icons/`.
- `di:name`: homarr-labs/dashboard-icons (3,400+ app logos). Fetched by the **server** from jsDelivr on first use and cached in `data/icons/`, so the browser never calls a CDN (privacy). It works offline after the first fetch.
- `si:name`: Simple Icons, same mechanism (optional, Phase 4).
- `https://…`: remote image, proxied and cached the same way.
- An uploaded file: stored in `data/uploads/` under a random name (never the original filename). It is served with `Content-Security-Policy: sandbox` and `X-Content-Type-Options: nosniff`, so an uploaded SVG cannot run script.
- UI chrome icons (pencil, handle, eye, plus…) are an inline SVG sprite of under 3 KB.

## 8. Feature parity checklist

Kept (✓), changed (~) or dropped (✗) relative to Flame 2.4:

| Feature | Plan |
|---|---|
| Apps CRUD, reorder, icons, description, public/private | ✓ |
| Categories + bookmarks CRUD, reorder, public/private | ✓ (+ drag across categories) |
| Pinning, separate /applications and /bookmarks pages | ~ replaced by `hidden` + inline edit mode |
| `useOrdering` (createdAt/name/orderId) | ✗ manual order + "Sort A→Z" action |
| Search: 12 built-in providers, custom providers, default/secondary provider, local search, same-tab options | ✓ |
| Greeting / day / month schemas, American date, show time, hide header/date | ✓ |
| Weather (temp, condition, humidity, wind, km/mi, °C/°F) | ~ Open-Meteo, no API key; city picker instead of raw lat/long |
| 16 built-in themes + custom themes (3 colors) | ✓ ported 1:1 |
| Custom CSS | ✓ |
| Docker labels `flame.name/url/icon/type`, `;`-separated multiples, Traefik v1/v2 rule fallback, `unpinStoppedApps` | ✓ same labels; `unpinStoppedApps` → `hideStoppedApps` |
| Remote Docker host (`dockerHost`) | ✓ plus `DOCKER_HOST=tcp://…` for docker-socket-proxy |
| Kubernetes ingress annotations `flame.pawelmalak/*` | ✓ same annotations, same RBAC |
| Password auth, session duration choice | ✓ cookie instead of JWT |
| Docker secrets | ~ `PASSWORD_FILE` (any `*_FILE` env) |
| Automatic DB backup per version | ~ `flame.json.bak` before every schema migration |
| WebSocket weather push | ✗ (polling on load) |
| Default password baked into the image (`flame_password`) | ✗ No default. Without `PASSWORD` the page works read-only and logs a warning. |

**Env vars:** `PASSWORD`, `PASSWORD_FILE`, `SECRET` (optional; otherwise `data/.secret`), `PORT` (5005), `DATA_DIR` (`/app/data`), `DOCKER_HOST`, `TZ`. `NODE_ENV` and `VERSION` go away (the version is embedded at build time with `-ldflags`).

## 9. Migration from Flame 2.x

Users mount the same `/app/data` volume. On start, Flame 3:
1. Finds `data/flame.json` → normal start.
2. Otherwise finds `data/db.sqlite` → starts empty and logs the migrate command. The user runs the one-shot `flame:migrate` image once (§11, Q2). It reads:
   - `db.sqlite`: apps, categories, bookmarks with order and public flags,
   - `config.json`: settings,
   - `themes.json`: custom themes,
   - `customQueries.json`, `flame.css` and `uploads/`.
   It writes `flame.json` and leaves every old file untouched (rollback = run the old image).
3. Otherwise → fresh install with defaults.

**Breaking changes to document in release notes:**
- The JSON API is new: anything scripting against `/api/*` must update. Old `Authorization-Flame` tokens are invalid.
- WeatherAPI key → Open-Meteo, and lat/long carry over.
- The image runs as non-root UID 65532:
  - Existing volumes owned by root need a one-time `chown -R 65532 /path/to/data`, or `user: "0:0"` in compose.
  - Docker discovery needs `group_add: [<docker GID>]`, or a docker-socket-proxy (recommended).
  - The release notes give copy-paste snippets for both.
- There is no default password.

## 10. Phases

Each phase ends with something that runs, plus a `→ verify` check.

**Phase 0: spike and measure (½ day).** Go is not installed on this machine yet (`brew install go`, or build inside `golang:1.26` in Docker).
- Build a hello-world server with `embed` + one template; measure the stripped binary per arch and the `scratch` image size.
- Measure the size of the embedded compressed MDI blob.
- → verify: numbers written into §1; budgets confirmed or adjusted before any feature work.

**Phase 1: core server (2–3 days).**
- `store`: types, load, atomic save, schema version, validation. Go tests cover round-trip, a crash mid-save (tmp file left behind), and invalid input.
- Auth: login/logout, cookie signing, rate limiter, Origin check. Tests cover a bad password, an expired cookie, a tampered cookie, and the rate limit.
- JSON API: CRUD + reorder for apps/categories/bookmarks/queries/themes, settings, CSS, uploads, export/import.
- Embedded static serving with gzip + immutable caching; `/healthz`; graceful shutdown.
- → verify: `go test ./...` green; a curl script exercises every endpoint.

**Phase 2: view mode (2–3 days).**
- Templates: header, search, apps, bookmarks; public/private filtering.
- CSS: base, layout grid, 16 ported themes, custom CSS injection, light/dark.
- JS: search (port `searchParser` + 12 providers, with a table-driven Go test for the prefix rules mirrored by a tiny JS self-check), clock/greeting.
- Weather: Open-Meteo ticker, WMO code → icon/label map, °C/°F, km/mi.
- Icons: the mdi resolver; bare names read as `mdi:`.
- → verify: the page renders with JS disabled; the Lighthouse performance score is 100; byte budgets from §1 are checked by a CI script.

**Phase 3: edit mode + settings (3–4 days).**
- Pointer-events DnD (mouse + touch + keyboard), section spans, `<dialog>` forms, icon picker, undo toast.
- Settings page: all groups from §5, theme editor with live preview.
- → verify: manual test matrix on desktop Chrome/Firefox/Safari and iOS Safari + Android Chrome (real devices or the simulator); every edit survives a reload.

**Phase 4: integrations (1–2 days).**
- Docker over the unix socket and over TCP, label parsing including Traefik v1/v2 rules (table-driven tests using real label sets taken from the current `useDocker.js` behaviour), hide-stopped option.
- Kubernetes ingress via the in-cluster API (tests use an `httptest` fake API server); `di:`, `si:` and URL icon cache.
- → verify: run against a local Docker with labelled containers; the k8s fake-server tests pass.

**Phase 5: mobile + PWA polish (1–2 days).**
- Phone layout, bottom search, bottom-sheet dialogs, safe areas, manifest, service worker, reduced motion.
- → verify: installable on Android; usable as a home-screen app on iOS; the page opens offline from cache.

**Phase 6: migration, packaging, CI (1–2 days).**
- Flame 2 importer with tests against a fixture `db.sqlite` + config/themes/queries made from the current schema (migrations 00–05).
- Dockerfile (multi-stage: `golang` → `scratch`), `docker buildx` for amd64/arm64/armv7, `HEALTHCHECK`.
- GitHub Actions: test, vet, byte-budget check, multi-arch build and push. There is no CI today.
- README rewrite and a migration guide.
- → verify: a real Flame 2.4 data dir migrates with nothing lost (item counts match, spot-check order and flags); image sizes match §1.

**Phase 7: cut-over.** Delete the Node server, `client/`, `k8s` kustomize leftovers that no longer apply, `.dev/` scripts and `skaffold.yaml` on the rewrite branch; release as 3.0.0.

Total: roughly 2–3 weeks of focused work.

## 11. Decisions (made 2026-12-09)

- **Q1 Frontend:** vanilla ES modules, no build step. Svelte 5 + Vite stays only as the fallback if edit mode outgrows vanilla.
- **Q2 Flame 2 importer:** a separate one-shot `:migrate` image (`docker run --rm -v data:/app/data flame:migrate`). The main binary never links SQLite. If it finds `db.sqlite` but no `flame.json`, it starts empty and logs the exact migrate command.
- **Q3 Branching:** `v3` branch in this repo.
- **Q4 Container user:** non-root UID 65532, with the chown / `group_add` / socket-proxy notes from §9 in the release notes.

## 12. Out of scope for 3.0 (name now, decide later)

Multiple pages/tabs, multi-user, per-user layouts, status checks (ping) on app cards, service widgets (Plex, Sonarr, …), i18n beyond the user-defined greeting/day/month schemas, YAML config mode for GitOps users (the JSON file already allows `cp`-based provisioning).
