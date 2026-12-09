# FlameGo

Self-hosted startpage for your server. FlameGo is a Go rewrite of [Flame](https://github.com/pawelmalak/flame) by Paweł Malak: **tiny** (a compressed image of about 5 MB, about 8 MB of RAM idle), **fast** (the home page is one server-rendered HTML response), edited from a **GUI** (no file editing) and works well on **mobile**. Its design is inspired by [SUI](https://github.com/jeroenpardon/sui).

## Features

- Apps and bookmark categories, edited in the browser: add, edit, hide, reorder by drag and drop (mouse, touch and keyboard); apps can be sorted into named categories (add, rename, reorder, drag apps between them), each category full, half, third or fill width
- Public and private items: visitors who are not logged in see only the public ones
- Search bar with local filtering, 13 web search providers via prefixes, and your own providers
- Password login (cookie session) that protects every change, with a per-client limit on failed attempts
- 16 built-in themes, a custom theme builder and custom CSS
- Docker and Kubernetes discovery: apps are added from container labels and ingress annotations
- Icons from Material Design Icons, dashboard-icons, Simple Icons, a URL or an upload
- Phone layout and installable PWA
- One static binary, no runtime dependencies: `linux/amd64`, `linux/arm64` and `linux/arm/v7`

## Build the image

FlameGo is not published to a registry: build the image from this repository.

```sh
git clone https://github.com/manatactical/flame2 flamego
cd flamego
docker build -t flamego:latest .
```

To build on one machine and run on another (for example on an Apple Silicon Mac for an x86 server), pick the server's platform and copy the image as a file:

```sh
docker build --platform linux/amd64 -t flamego:latest .
docker save flamego:latest | gzip > flamego-amd64.tar.gz

# on the server
gunzip -c flamego-amd64.tar.gz | docker load
```

In Portainer, upload the `.tar.gz` under **Images → Import** instead of running `docker load`.

## Quick start

```sh
docker volume create flamego-data
docker run -d --name flamego --restart unless-stopped -p 5005:5005 \
  -v flamego-data:/app/data \
  -e PASSWORD=change_me \
  flamego:latest
```

Open <http://localhost:5005>. Without `PASSWORD` the page works read-only, login is disabled and a warning is logged. There is no default password.

The container runs as UID 65532. A named volume gets the right owner automatically; a bind mount such as `-v ./data:/app/data` must be writable by that UID: `chown -R 65532 ./data`.

### Compose or Portainer stack

[`compose.yaml`](compose.yaml) runs the local image with a `./data` bind mount (`docker compose up -d`). For a Portainer stack (**Stacks → Add stack**), paste this version with a named volume:

```yaml
services:
  flamego:
    image: flamego:latest
    pull_policy: never        # local image, never pulled from a registry
    container_name: flamego
    restart: unless-stopped
    ports:
      - "5005:5005"
    volumes:
      - flamego-data:/app/data
    environment:
      PASSWORD: change_me
      TZ: Europe/Warsaw

volumes:
  flamego-data:
```

To upgrade, build or import the new image and recreate the container on the same volume.

## Configuration

| Variable | Default | Description |
|---|---|---|
| `PORT` | `5005` | HTTP port |
| `DATA_DIR` | `/app/data` | Where FlameGo stores its data |
| `PASSWORD` | none | Login password. Unset = read-only, no login |
| `PASSWORD_FILE` | none | Read the password from this file (Docker secret). Wins over `PASSWORD` |
| `SECRET` | generated | Key that signs session cookies. Unset = generated once in `DATA_DIR/.secret` |
| `SECRET_FILE` | none | Read `SECRET` from this file |
| `DOCKER_HOST` | `unix:///var/run/docker.sock` | Docker API for discovery, e.g. `tcp://socket-proxy:2375` |
| `TRUSTED_PROXIES` | none | Comma-separated IPs or CIDRs of reverse proxies (e.g. `10.0.0.0/8,192.168.1.5`). `X-Forwarded-For` is only trusted from these, for the login rate limit |
| `TZ` | UTC | Time zone for the clock |

The image has a `HEALTHCHECK` (`/flame healthcheck`) and the server answers `GET /healthz`.

### Behind a reverse proxy

- Set `TRUSTED_PROXIES` to your proxy's address. Otherwise every visitor shares the proxy's IP, and 5 wrong passwords from anyone block logins for everyone for 15 minutes.
- Changes are protected against cross-site requests with the browser's `Sec-Fetch-Site` header, so proxies that rewrite `Host` work. Older browsers without that header fall back to comparing `Origin` with `Host` or `X-Forwarded-Host`.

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

The labels are the same as in Flame, so existing containers need no changes. Use `;` to define several apps in one container: `flame.name=A;B`, `flame.url=https://a;https://b`, `flame.icon=a;b`. The "hide stopped apps" setting hides apps of stopped containers.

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

### Giving FlameGo access to Docker

Mount the socket read-only. FlameGo runs as non-root, so it also needs the socket's group:

```yaml
services:
  flamego:
    image: flamego:latest
    volumes:
      - flamego-data:/app/data
      - /var/run/docker.sock:/var/run/docker.sock:ro
    group_add:
      - "999" # output of: stat -c %g /var/run/docker.sock
```

Preferred: do not give FlameGo the socket at all, put a [docker-socket-proxy](https://github.com/Tecnativa/docker-socket-proxy) in front of it. Discovery only lists containers:

```yaml
services:
  flamego:
    image: flamego:latest
    volumes:
      - flamego-data:/app/data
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

For a remote host, set the Docker host in Settings (for example `tcp://192.168.1.10:2375`) instead of using `DOCKER_HOST`. Visitors who are not logged in never see this value.

## Kubernetes integration

Enable the Kubernetes integration in Settings and annotate your ingresses (same annotations as Flame):

```yaml
metadata:
  annotations:
    flame.pawelmalak/type: app
    flame.pawelmalak/name: My app
    flame.pawelmalak/url: https://example.com
    flame.pawelmalak/icon: di:grafana # optional, default "kubernetes"
```

FlameGo reads ingresses through the in-cluster API with its service account, so that account needs this RBAC:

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

Bind it with a `ClusterRoleBinding` to the service account FlameGo runs as. Examples are in [`k8s/base`](k8s/base); push your image to a registry the cluster can pull from and set it in `deployment.yaml`.

## Icons

An icon is a string with an optional prefix:

| Syntax | Source |
|---|---|
| `docker` or `mdi:docker` | [Material Design Icons](https://pictogrammers.com/library/mdi/). Bare names are read as `mdi:`, so Flame icons keep working |
| `di:jellyfin` | [dashboard-icons](https://github.com/homarr-labs/dashboard-icons) (app logos) |
| `si:github` | [Simple Icons](https://simpleicons.org/) |
| `https://example.com/icon.png` | Any image URL |
| an uploaded file | Upload it in the editor. It is served with a restrictive CSP, so an uploaded SVG cannot run script |

`di:`, `si:` and URL icons are fetched by the server, not your browser, and cached in `data/icons/`.

## Search

Type anything to filter your apps and bookmarks; Enter opens the top match. With no match, Enter opens what you typed if it is a URL, or searches the web with the default provider (with the secondary provider when the default is local search, as it is out of the box). Type a prefix, a space and your query to pick a provider, for example `/g what is docker`.

| Prefix | Provider | Prefix | Provider |
|---|---|---|---|
| `/l` | Local search | `/r` | Reddit |
| `/d` | DuckDuckGo | `/sp` | Spotify |
| `/g` | Google | `/mv` | The Movie Database |
| `/yt` | YouTube | `/td` | Tidal |
| `/w` | Wikipedia | `/dz` | Deezer |
| `/im` | IMDb | `/ds` | Disroot |
| `/q` | Qwant | | |

Add your own providers in Settings: a name, a prefix (up to 16 letters, digits or `_ / ! . -`) and a URL template. The query is appended to the URL, or put where `%s` is. Renaming or deleting a provider updates the default and secondary search settings that use it.

## Themes and custom CSS

Sixteen themes are built in: blackboard, gazette, espresso, cab, cloud, lime, white, tron, blues, passion, chalk, paper, neon, pumpkin, onedark and mint, plus Automatic, which follows the system's light or dark mode. A theme is three colors (background, primary, accent); make your own in the theme editor, under a name that is not a built-in one. For anything else use custom CSS, which is saved in `data/flame.css` and loaded after the built-in styles.

## Coming from Flame 2.x

FlameGo does **not read Flame 2's `db.sqlite`**. A one-shot migrator converts it once and leaves the old files untouched:

```sh
cp -a /path/to/data /path/to/data.flame2                 # back up first
docker build --target migrate -t flamego:migrate .
docker run --rm -v /path/to/data:/app/data flamego:migrate
```

It writes `flame.json` (`-force` replaces an existing one, saved as `flame.json.bak`), prints how many items were migrated or skipped and, run as root, gives the directory to UID 65532. Then start FlameGo on the same directory. To roll back, run Flame 2 on the backup.

Main differences from Flame 2: there is no default password, the container runs as non-root, the JSON API is new (old `Authorization-Flame` tokens are invalid), ordering is manual (drag and drop), unpinned items became hidden items shown only in edit mode, the weather widget is gone, and `unpinStoppedApps` is now `hideStoppedApps`.

## Development

Go only: no Node, no npm, no build step for the frontend.

```sh
go run .                  # http://localhost:5005, data in ./data
go test ./...
go vet ./...

# the migrator is a separate module (it links SQLite)
cd cmd/flame-migrate && go test ./...

# images
docker build -t flamego .                              # main image
docker build --target migrate -t flamego:migrate .     # migrator
docker buildx build --platform linux/amd64,linux/arm64,linux/arm/v7 -t flamego .
```

The Go module path is still `github.com/pawelmalak/flame`.

## License

MIT, as the original Flame. See [LICENSE.md](LICENSE.md).
