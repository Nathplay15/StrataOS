#!/bin/bash
# Checks that every web address of the TV app catalog answers over HTTPS
# (not run by CI: the services' sites change, block robots or other
# countries). Run it before publishing a catalog change; keep the output.
#
#   packaging/check-tv-catalog.sh [catalog.json] > check.log
#
# OK: an HTTP answer (2xx/3xx, after redirections); REFUSED: the site's
# server answers but turns robots or this country away (401/403/406/429:
# alive, not provable further without a browser); TLS: the certificate is
# valid but no HTTP answer came (blocked from this country); DEAD: no
# answer at all, or 404/410/5xx: check the service by hand.
set -uo pipefail
cd "$(dirname "$0")/.."
CAT=${1:-backend/internal/tvapps/catalog.json}
UA="Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36"
echo "# TV app catalog check, $(date -u +%Y-%m-%dT%H:%MZ)"
python3 -I -c 'import json,sys
for a in json.load(open(sys.argv[1]))["apps"]:
    if a.get("url"): print(a["id"], a["url"])' "$CAT" | while read -r id url; do
  r=$(curl -sS -o /dev/null -L --max-redirs 8 -m 25 -A "$UA" -w '%{http_code} %{url_effective}' "$url" 2>/dev/null)
  code=${r%% *}
  # Some sites want a browser's Accept header, others refuse it.
  case "$code" in 2??|3??) ;; *)
    r2=$(curl -sS -o /dev/null -L --max-redirs 8 -m 25 -A "$UA" -H "Accept: text/html" -w '%{http_code} %{url_effective}' "$url" 2>/dev/null)
    case "${r2%% *}" in 2??|3??) r=$r2; code=${r%% *} ;; esac ;;
  esac
  case "$code" in
    2??|3??) st=OK ;;
    401|403|406|429) st=REFUSED ;;
    *)
      host=$(python3 -I -c 'import sys,urllib.parse; print(urllib.parse.urlparse(sys.argv[1]).hostname)' "$url")
      if [ "$code" = 000 ] && curl -sS -o /dev/null -m 15 -w '%{ssl_verify_result}' "https://$host/" 2>/dev/null | grep -q '^0$' ||
         { [ "$code" = 000 ] && timeout 15 openssl s_client -connect "$host:443" -servername "$host" -verify_return_error </dev/null >/dev/null 2>&1; }; then
        st=TLS
      else
        st=DEAD
      fi ;;
  esac
  printf '%-8s %-14s %s -> %s\n' "$st" "$id" "$url" "$r"
done
