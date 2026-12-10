#!/bin/bash
# Publishes the catalog of TV apps (backend/internal/tvapps/catalog.json)
# into DIR (the website's tv/ folder) with a detached armored signature
# (catalog.json.asc) made by the archive key, the one APT trusts on every
# NAS (make-repo.sh sign: $APT_SIGNING_KEY in CI). NAS check it every day
# (tvapps/update.go): a catalog fix ships without a StrataOS release, as
# long as its "version" grows.
#
#   publish-tv-catalog.sh DIR
set -euo pipefail
cd "$(dirname "$0")/.."
DIR=${1:?usage: publish-tv-catalog.sh DIR}
SRC=backend/internal/tvapps/catalog.json
# The NAS validates it fully (the Go tests do too): here only what would
# break the publication.
python3 -I - "$SRC" <<'PY'
import json, sys
c = json.load(open(sys.argv[1]))
assert isinstance(c.get("version"), int) and c["version"] >= 2026121001, "no date version"
assert isinstance(c.get("apps"), list) and 0 < len(c["apps"]) <= 1000, "no apps"
ids = [a["id"] for a in c["apps"]]
assert len(ids) == len(set(ids)), "duplicate id"
for a in c["apps"]:
    assert not a.get("url") or a["url"].startswith("https://"), a["id"]
print(f"TV app catalog version {c['version']}: {len(ids)} apps")
PY
mkdir -p "$DIR"
cp "$SRC" "$DIR/catalog.json"
./packaging/make-repo.sh sign "$DIR/catalog.json"
ls -l "$DIR"
