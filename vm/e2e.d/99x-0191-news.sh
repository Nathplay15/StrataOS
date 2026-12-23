# shellcheck shell=bash
# News app (0.19.1): feeds per account, without depending on the Internet:
# internal addresses refused (the NAS never fetches them); an OPML import
# adds feeds and folders (the NAS fetches them in the background); the feeds
# are private to their owner (another account, even an administrator, gets
# "not found"), shared with an account, exported as OPML; the picture proxy
# only serves addresses it signed itself; the app turned off by an
# administrator leaves the menus (GET /api/ui appsOff); the feeds in the
# encrypted configuration backup only; a deleted account takes its feeds.
section "News app: feeds, OPML, privacy, sharing, picture proxy, turned off"

ncode() {
  local body='{}'
  [ -n "${4:-}" ] && body=$4
  curl -s -o /dev/null -w '%{http_code}' -b "$1" -X "$2" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$3" -d "$body"
}

check "empty to start with" "$(u GET /api/news | py 'print(type(d["feeds"]).__name__, d["images"], d["intervalMin"])')" "list True 60"

# Internal addresses: refused before anything is fetched.
for U in "http://127.0.0.1:7070/" "http://192.0.2.1/rss" "http://[::1]/feed" "http://169.254.169.254/latest/meta-data/" "http://10.0.0.1/rss"; do
  check "feed refused: $U" "$(u POST /api/news/feeds -d "{\"url\":\"$U\"}")" "Only public sites can be followed."
done
check "not a web address refused" "$(u POST /api/news/feeds -d '{"url":"file:///etc/passwd"}')" "Enter the address of a site"

# OPML import: public feeds added with their folder, internal ones left out.
cat > "$TMP/news.opml" <<'OPML'
<?xml version="1.0"?><opml version="2.0"><head><title>e2e</title></head><body>
<outline text="Presse e2e"><outline text="Exemple e2e" type="rss" xmlUrl="https://example.com/e2e-feed.xml"/></outline>
<outline text="Autre e2e" xmlUrl="https://example.org/e2e-rss"/>
<outline text="Interne" xmlUrl="http://192.168.0.1/rss"/><outline text="Fichier" xmlUrl="file:///etc/shadow"/>
</body></opml>
OPML
check "OPML import" "$(curl -s -b "$J2" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/octet-stream' --data-binary "@$TMP/news.opml" "$B/api/news/opml" | py 'print(d["found"], d["added"], d["refused"])')" "3 2 1"
check "OPML import again: already followed" "$(curl -s -b "$J2" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/octet-stream' --data-binary "@$TMP/news.opml" "$B/api/news/opml" | py 'print(d["added"], d["known"])')" "0 2"
check "not an OPML file refused" "$(curl -s -b "$J2" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/octet-stream' --data-binary '<html><body>x</body></html>' "$B/api/news/opml")" "not a list of feeds"
FID=$(u GET /api/news | py 'print(next(f["id"] for f in d["feeds"] if f["url"]=="https://example.com/e2e-feed.xml"))')
check "feed in its folder" "$(u GET /api/news | py 'print(sorted(d["folders"]), [f["folder"] for f in d["feeds"] if f["url"]=="https://example.com/e2e-feed.xml"])')" "['Presse e2e'] ['Presse e2e']"
check "renamed and moved" "$(u PUT "/api/news/feeds/$FID" -d '{"title":"Mon flux e2e","folder":"Divers"}' | py 'print(d["title"], d["folder"])')" "Mon flux e2e Divers"
check "OPML export" "$(curl -s -b "$J2" -H 'X-Strata: 1' -D "$TMP/news.h" "$B/api/news/opml" | grep -c 'xmlUrl="https://example.com/e2e-feed.xml"') $(grep -ci 'attachment' "$TMP/news.h")" "1 1"

# Private: another account and the administrator get "not found".
J5=$TMP/j5
c POST /api/users -d '{"username":"e2enews","password":"News-Pass-2026","role":"user"}' >/dev/null
curl -s -c "$J5" -b "$J5" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/login" -d '{"username":"e2enews","password":"News-Pass-2026"}' >/dev/null
nro() { local m=$1 p=$2; shift 2; curl -s -b "$J5" -c "$J5" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
check "other account: feed not found" "$(ncode "$J5" PUT "/api/news/feeds/$FID" '{"title":"x"}') $(ncode "$J5" DELETE "/api/news/feeds/$FID") $(ncode "$J5" PUT "/api/news/feeds/$FID/share" '{"users":["e2enews"]}') $(ncode "$J5" POST "/api/news/feeds/$FID/refresh") $(ncode "$J5" POST /api/news/read "{\"feed\":\"$FID\"}")" "404 404 404 404 404"
check "administrator: feed not found either" "$(ncode "$J" PUT "/api/news/feeds/$FID" '{"title":"x"}') $(ncode "$J" DELETE "/api/news/feeds/$FID")" "404 404"
check "not in the other account's lists" "$(nro GET /api/news | py 'print(len(d["feeds"]))') $(nro GET /api/news/items | py 'print(d["total"])') $(curl -s -b "$J5" -H 'X-Strata: 1' "$B/api/news/opml" | grep -c example.com)" "0 0 0"

# Shared with the other account: it sees it, cannot change it.
check "shared" "$(u PUT "/api/news/feeds/$FID/share" -d '{"users":["e2enews"]}' | py 'print(d["share"]["users"])')" "['e2enews']"
check "unknown account refused" "$(u PUT "/api/news/feeds/$FID/share" -d '{"users":["nobody-e2e"]}')" "unknown account"
check "the other account sees it" "$(nro GET /api/news | py 'print([(f["title"], f["mine"], f["owner"], f["share"]["users"]) for f in d["feeds"]])')" "[('Mon flux e2e', False, '$USER_NAME', [])]"
check "shared: change refused" "$(ncode "$J5" PUT "/api/news/feeds/$FID" '{"title":"x"}') $(ncode "$J5" DELETE "/api/news/feeds/$FID")" "403 403"

# The picture proxy only serves addresses the NAS signed.
check "picture proxy: unsigned address refused" "$(ncode "$J2" GET '/api/news/img?u=https%3A%2F%2Fexample.com%2Fa.png&s=forged')" "404"
check "picture proxy: needs a session" "$(curl -s -o /dev/null -w '%{http_code}' "$B/api/news/img?u=x&s=y")" "401"

# Turned off by an administrator: refused, out of the menus, fetching stops; feeds kept.
check "a user cannot change the settings" "$(ncode "$J2" PUT /api/news/settings '{"off":true}')" "403"
check "five minutes refused" "$(ncode "$J" PUT /api/news/settings '{"intervalMin":5}')" "400"
check "turned off" "$(c PUT /api/news/settings -d '{"off":true}' | py 'print(d["off"], d["count"] >= 2)')" "True True"
check "refused while off" "$(ncode "$J2" GET /api/news)" "403"
check "out of the users' menus" "$(u GET /api/ui | py 'print("news" in (d.get("appsOff") or []))')" "True"
c PUT /api/news/settings -d '{"off":false}' >/dev/null
check "back on, feeds kept" "$(u GET /api/news | py 'print(len(d["feeds"]) >= 2)')" "True"

# In the encrypted configuration backup (never in the plain part).
EXP=$(c POST /api/config/export -d '{"secrets":true,"passphrase":"News-Backup-2026"}')
check "configuration backup: not in clear" "$(echo "$EXP" | grep -c 'e2e-feed.xml')" "0"

# Stop following; a deleted account loses what was shared with it.
check "stop following" "$(ncode "$J2" DELETE "/api/news/feeds/$FID")" "200"
check "gone for the other account too" "$(nro GET /api/news | py 'print(len(d["feeds"]))')" "0"
c DELETE /api/users/e2enews >/dev/null
for F in $(u GET /api/news | py 'print(" ".join(f["id"] for f in d["feeds"] if "e2e" in f["url"]))'); do
  u DELETE "/api/news/feeds/$F" >/dev/null
done
check "clean" "$(u GET /api/news | py 'print(sum(1 for f in d["feeds"] if "e2e" in f["url"]))')" "0"
