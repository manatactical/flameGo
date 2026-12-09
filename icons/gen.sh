#!/bin/sh
# Regenerates mdi.txt.gz ("kebab-name pathdata" per line) from the latest @mdi/js + @mdi/svg (names/aliases); run manually, never at build time. Set DOCKER_ARGS (e.g. "--dns 1.1.1.1") if needed.
set -e
cd "$(dirname "$0")"
docker run --rm $DOCKER_ARGS -v "$PWD:/out" node:22-alpine sh -c '
set -e
cd /tmp && npm pack @mdi/js @mdi/svg >/dev/null 2>&1
for f in mdi-*.tgz; do mkdir "x-$f" && tar xzf "$f" -C "x-$f"; done
cat > gen.js <<"JS"
const fs = require("fs");
const dir = (p) => fs.readdirSync(".").find((d) => d.startsWith("x-" + p)) + "/package/";
const js = fs.readFileSync(dir("mdi-js") + "mdi.js", "utf8");
const paths = {};
for (const m of js.matchAll(/export var (mdi\w+) = "([^"]+)"/g)) paths[m[1]] = m[2];
const meta = JSON.parse(fs.readFileSync(dir("mdi-svg") + "meta.json", "utf8"));
// Same mapping Flame 2 used (iconParser.ts): kebab-name -> mdiPascalCase.
const key = (n) => "mdi" + n.split("-").map((w) => w[0].toUpperCase() + w.slice(1)).join("");
const out = new Map();
for (const i of meta) for (const n of [i.name, ...i.aliases]) if (paths[key(n)]) out.set(n, paths[key(n)]);
fs.writeFileSync("mdi.txt", [...out].sort().map(([n, d]) => n + " " + d).join("\n") + "\n");
console.error(out.size + " icons, @mdi/js " + require("./" + dir("mdi-js") + "package.json").version);
JS
node gen.js
gzip -9nc mdi.txt > /out/mdi.txt.gz
'
