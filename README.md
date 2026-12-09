# Flame

Self-hosted startpage for your server, rewritten in Go. Flame 3 is **tiny** (a compressed image of about 4 MB, about 8 MB of RAM idle), **fast** (the home page is one server-rendered HTML response), edited from a **GUI** (no file editing) and works well on **mobile**. Its design is inspired by [SUI](https://github.com/jeroenpardon/sui).

## Features

- Apps and bookmark categories, edited in the browser: add, edit, hide, reorder by drag and drop (mouse, touch and keyboard)
- Public and private items: visitors who are not logged in see only the public ones
- Search bar with local filtering, 12 web search providers via prefixes, and your own providers
- Password login (cookie session) that protects every change
- 16 built-in themes, a custom theme builder and custom CSS
- Docker and Kubernetes discovery: apps are added from container labels and ingress annotations
- Icons from Material Design Icons, dashboard-icons, Simple Icons, a URL or an upload
- Phone layout and installable PWA
- One static binary, no runtime dependencies: `linux/amd64`, `linux/arm64` and `linux/arm/v7`

## Quick start

```sh
docker run -d --name flame -p 5005:5005 \
  -v "$PWD/data:/app/data" \
  -e PASSWORD=change_me \
  pawelmalak/flame:latest
```

The container runs as UID 65532, so the data directory must be writable by it: `chown -R 65532 ./data`.

Or with Compose, using [`compose.yaml`](compose.yaml):

```sh
docker compose up -d
```

Open <http://localhost:5005>. Without `PASSWORD` the page works read-only, login is disabled and a warning is logged. There is no default password.

Images: [`pawelmalak/flame`](https://hub.docker.com/r/pawelmalak/flame) (`latest`, `3.0.0`, ...) for amd64, arm64 and armv7.

## Configuration

| Variable | Default | Description |
|---|---|---|
| `PORT` | `5005` | HTTP port |
| `DATA_DIR` | `/app/data` | Where Flame stores its data |
| `PASSWORD` | none | Login password. Unset = read-only, no login |
| `PASSWORD_FILE` | none | Read the password from this file (Docker secret). Wins over `PASSWORD` |
| `SECRET` | generated | Key that signs session cookies. Unset = generated once in `DATA_DIR/.secret` |
| `SECRET_FILE` | none | Read `SECRET` from this file |
| `DOCKER_HOST` | `unix:///var/run/docker.sock` | Docker API for discovery, e.g. `tcp://socket-proxy:2375` |
| `TRUSTED_PROXIES` | none | Comma-separated IPs or CIDRs of reverse proxies (e.g. `10.0.0.0/8,192.168.1.5`). `X-Forwarded-For` is only trusted from these, for the login rate limit |
| `TZ` | UTC | Time zone for the clock |

The image has a `HEALTHCHECK` (`/flame healthcheck`) and the server answers `GET /healthz`.

## Data directory

Everything lives in the volume mounted at `/app/data`. To back up, copy it.

```
data/
├── flame.json   settings, layout, apps, categories, bookmarks, search providers, custom themes
├── flame.css    your custom CSS (edit it directly if you like)
├── uploads/     uploaded icons
├── icons/       cache of icons fetched from the internet
└── .secret      cookie signing key (generated on first start)
```

## Docker integration

Enable the Docker integration in Settings, then label your containers:

| Label | Description |
|---|---|
| `flame.type` | Required. Must start with `app` (`application` or `app`) |
| `flame.name` | Required. App name |
| `flame.url` | Required, unless a Traefik `Host` rule is found (v1 `Host:` and v2 ``Host(`...`)`` labels are used as a fallback) |
| `flame.icon` | Optional. Default `docker`. See [Icons](#icons) |

Use `;` to define several apps in one container: `flame.name=A;B`, `flame.url=https://a;https://b`, `flame.icon=a;b`. The "hide stopped apps" setting hides apps of stopped containers.

```yaml
services:
  jellyfin:
    image: jellyfin/jellyfin
    labels:
      - flame.type=app
      - flame.name=Jellyfin
      - flame.url=https://jellyfin.example.com
      - flame.icon=di:jellyfin
```

### Giving Flame access to Docker

Mount the socket read-only. Flame runs as non-root, so it also needs the socket's group:

```yaml
services:
  flame:
    image: pawelmalak/flame:latest
    volumes:
      - ./data:/app/data
      - /var/run/docker.sock:/var/run/docker.sock:ro
    group_add:
      - "999" # output of: stat -c %g /var/run/docker.sock
```

Preferred: do not give Flame the socket at all, put a [docker-socket-proxy](https://github.com/Tecnativa/docker-socket-proxy) in front of it. Discovery only lists containers:

```yaml
services:
  flame:
    image: pawelmalak/flame:latest
    volumes:
      - ./data:/app/data
    environment:
      DOCKER_HOST: tcp://socket-proxy:2375
    depends_on: [socket-proxy]

  socket-proxy:
    image: tecnativa/docker-socket-proxy
    environment:
      CONTAINERS: 1
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock:ro
```

For a remote host, set the Docker host in Settings (for example `tcp://192.168.1.10:2375`) instead of using `DOCKER_HOST`.

## Kubernetes integration

Enable the Kubernetes integration in Settings and annotate your ingresses:

```yaml
metadata:
  annotations:
    flame.pawelmalak/type: app
    flame.pawelmalak/name: My app
    flame.pawelmalak/url: https://example.com
    flame.pawelmalak/icon: di:grafana # optional, default "kubernetes"
```

Flame reads ingresses through the in-cluster API with its service account, so that account needs this RBAC:

```yaml
kind: ClusterRole
apiVersion: rbac.authorization.k8s.io/v1
metadata:
  name: flame
rules:
- apiGroups: ["networking.k8s.io"]
  resources: ["ingresses"]
  verbs: ["get", "list", "watch"]
```

Bind it with a `ClusterRoleBinding` to the service account Flame runs as. Examples are in [`k8s/base`](k8s/base).

## Icons

An icon is a string with an optional prefix:

| Syntax | Source |
|---|---|
| `docker` or `mdi:docker` | [Material Design Icons](https://pictogrammers.com/library/mdi/). Bare names are read as `mdi:`, so Flame 2 icons keep working |
| `di:jellyfin` | [dashboard-icons](https://github.com/homarr-labs/dashboard-icons) (app logos) |
| `si:github` | [Simple Icons](https://simpleicons.org/) |
| `https://example.com/icon.png` | Any image URL |
| an uploaded file | Upload it in the editor. It is served with a restrictive CSP, so an uploaded SVG cannot run script |

`di:`, `si:` and URL icons are fetched by the server, not your browser, and cached in `data/icons/`.

## Search

Type a prefix, a space and your query, for example `/g what is docker`. Without a prefix, Flame filters your apps and bookmarks.

| Prefix | Provider | Prefix | Provider |
|---|---|---|---|
| `/l` | Local search | `/r` | Reddit |
| `/d` | DuckDuckGo | `/sp` | Spotify |
| `/g` | Google | `/mv` | The Movie Database |
| `/yt` | YouTube | `/td` | Tidal |
| `/w` | Wikipedia | `/dz` | Deezer |
| `/im` | IMDb | `/ds` | Disroot |

Add your own providers in Settings (a name, a prefix and a URL template).

## Themes and custom CSS

Sixteen themes are built in: blackboard, gazette, espresso, cab, cloud, lime, white, tron, blues, passion, chalk, paper, neon, pumpkin, onedark and mint. A theme is three colors (background, primary, accent); make your own in the theme editor. For anything else use custom CSS, which is saved in `data/flame.css` and loaded after the built-in styles.

## Upgrading from Flame 2.x

Flame 3 is a new codebase and **does not read `db.sqlite` itself**. A one-shot migration image does it once. Your old files are left untouched.

1. Stop Flame 2 and back up your data directory: `cp -a /path/to/data /path/to/data.flame2`.
2. Run the migrator against the same directory:

   ```sh
   docker run --rm -v /path/to/data:/app/data pawelmalak/flame:migrate
   ```

   It reads `db.sqlite`, `config.json`, `themes.json`, `customQueries.json`, `flame.css` and `uploads/`, writes `flame.json`, and prints how many items of each kind were migrated or skipped. Add `-force` to replace an existing `flame.json` (the old one is saved as `flame.json.bak`). When run as root, it also changes the owner of the directory to 65532, which the new image needs.
3. Start the new image on the same directory (`pawelmalak/flame:latest`, see [Quick start](#quick-start)). If it finds `db.sqlite` but no `flame.json`, it starts empty and logs the migrate command, with `-force` because the empty `flame.json` now exists.

**Rollback:** the old files are unchanged, so run the Flame 2 image again on the same directory. If you changed the owner of the directory, `chown -R` it back to the user Flame 2 ran as (root by default).

### What changes

- **No default password.** Set `PASSWORD` or `PASSWORD_FILE`. Without it the page is read-only.
- **Non-root container (UID 65532).** A volume owned by root needs a one-time `chown -R 65532 /path/to/data` (the migrator does it for you), or `user: "0:0"` in Compose.
- **Docker discovery** needs `group_add` with the socket's group, or a docker-socket-proxy (recommended). See [Docker integration](#docker-integration).
- **New JSON API.** Anything scripting against `/api/*` must be updated, and old `Authorization-Flame` tokens are invalid. Login uses a signed cookie.
- **Ordering is manual.** The `useOrdering` setting (createdAt, name, orderId) is gone; items keep their current order and you can reorder them by dragging.
- **Pinning became hiding.** There are no separate `/applications` and `/bookmarks` pages; unpinned items are hidden items that show only in edit mode.
- `unpinStoppedApps` is now `hideStoppedApps`. `NODE_ENV` and `VERSION` environment variables are gone.
- The Docker labels and Kubernetes annotations are unchanged.

## Development

Go only: no Node, no npm, no build step for the frontend.

```sh
git clone https://github.com/pawelmalak/flame
cd flame

go run .                  # http://localhost:5005, data in ./data
go test ./...
go vet ./...

# the migrator is a separate module (it links SQLite)
cd cmd/flame-migrate && go test ./...

# images
docker build -t flame .                              # main image
docker build --target migrate -t flame:migrate .     # migrator
docker buildx build --platform linux/amd64,linux/arm64,linux/arm/v7 -t flame .
```

Measured so far, before the UI was finished: compressed `scratch` images of 4.2 MB (amd64), 3.8 MB (arm64) and 4.1 MB (armv7), and 8.2 MiB of idle RSS.

## License

See [LICENSE.md](LICENSE.md).
