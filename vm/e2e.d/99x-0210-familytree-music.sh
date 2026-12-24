# shellcheck shell=bash
# 0.21: the chart of many generations of the Family tree (laid out by the
# server: ancestors above, descendants below, columns that never overlap;
# "to share": people who may be alive keep only their surname; 404 for
# another account) and the music player that goes on between pages (the
# player lives above the pages of the interface: checked in the served
# bundle, the browser itself is not driven here).
section "Family tree chart of many generations; music player across pages"
F5=$(mktemp)
f5() { local m=$1 p=$2; shift 2; curl -s -b "$F5" -c "$F5" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
c POST /api/users -d '{"username":"chartbob","password":"Chart-Bob-Pass-1","role":"user","groups":[]}' >/dev/null
f5 POST /api/login -d '{"username":"chartbob","password":"Chart-Bob-Pass-1"}' >/dev/null

TID=$(u POST /api/familytree/trees -d '{"name":"Arbre e2e"}' | py 'print(d["id"])')
T=/api/familytree/trees/$TID
ZOE=$(u POST "$T/people" -d '{"given":"Zoé","surname":"Martin","sex":"F","birth":{"date":{"y":1995},"place":"Lyon"}}' | py 'print(d["person"])')
# Four generations above Zoé: father, grandfather, great-grandparents (dead).
add() { u POST "$T/people" -d "$1" | py 'print(d["person"])'; }
PAUL=$(add "{\"given\":\"Paul\",\"surname\":\"Martin\",\"sex\":\"M\",\"to\":\"$ZOE\",\"as\":\"parent\",\"birth\":{\"date\":{\"y\":1965}}}")
add "{\"given\":\"Anne\",\"surname\":\"Durand\",\"sex\":\"F\",\"to\":\"$ZOE\",\"as\":\"parent\",\"birth\":{\"date\":{\"y\":1967}}}" >/dev/null
JEAN=$(add "{\"given\":\"Jean\",\"surname\":\"Martin\",\"sex\":\"M\",\"to\":\"$PAUL\",\"as\":\"parent\",\"birth\":{\"date\":{\"y\":1930}},\"death\":{\"date\":{\"y\":2001}}}")
LOUIS=$(add "{\"given\":\"Louis\",\"surname\":\"Martin\",\"sex\":\"M\",\"to\":\"$JEAN\",\"as\":\"parent\",\"birth\":{\"date\":{\"y\":1900}},\"dead\":true}")
add "{\"given\":\"Rose\",\"surname\":\"Petit\",\"sex\":\"F\",\"to\":\"$JEAN\",\"as\":\"parent\",\"birth\":{\"date\":{\"y\":1902}},\"dead\":true}" >/dev/null
# Zoé's children and a grandchild.
add "{\"given\":\"Léo\",\"surname\":\"Martin\",\"to\":\"$ZOE\",\"as\":\"child\",\"birth\":{\"date\":{\"y\":2020}}}" >/dev/null
MIA=$(add "{\"given\":\"Mia\",\"surname\":\"Martin\",\"to\":\"$ZOE\",\"as\":\"child\",\"birth\":{\"date\":{\"y\":2018}}}")
add "{\"given\":\"Noé\",\"surname\":\"Martin\",\"to\":\"$MIA\",\"as\":\"child\"}" >/dev/null

check "chart: generations up and down" "$(u GET "$T/chart?root=$ZOE&up=12&down=12" | py 'c=d["chart"]; print(c["up"], c["down"], len(c["nodes"]), c["hidden"])')" "3 2 9 0"
check "chart: one generation up, more above marked" "$(u GET "$T/chart?root=$ZOE&up=1&down=0" | py "c=d['chart']; print(len(c['nodes']), [n['given'] for n in c['nodes'] if n.get('more') and n['gen']<0])")" "3 ['Paul']"
check "chart: children by birth, linked to their parent" "$(u GET "$T/chart?root=$ZOE&up=0&down=1" | py "c=d['chart']; ks=sorted([n for n in c['nodes'] if n['gen']==1], key=lambda n: n['x']); print([n['given'] for n in ks], all(n['link']==c['nodes'][0]['key'] for n in ks))")" "['Mia', 'Léo'] True"
check "chart: no two boxes of a generation overlap" "$(u GET "$T/chart?root=$ZOE&up=12&down=12" | py "
from collections import defaultdict
g=defaultdict(list)
for n in d['chart']['nodes']: g[n['gen']].append(n['x'])
print(all(b-a>=1 for xs in g.values() for a,b in zip(sorted(xs),sorted(xs)[1:])))")" "True"
check "chart opens on the tree's person by default" "$(u GET "$T/chart" | py 'print(d["chart"]["root"] == d["chart"]["nodes"][0]["id"])')" "True"
check "chart to share: the living keep their surname only" "$(u GET "$T/chart?root=$ZOE&up=12&down=12&living=hide" | py "
ns={n['id']:n for n in d['chart']['nodes']}
z=ns['$ZOE']; print(repr(z.get('given')), z['surname'], z.get('living'), 'birth' in z, d['chart']['hidden'])")" "'' Martin True False 6"
check "chart to share: the dead keep their details" "$(u GET "$T/chart?root=$ZOE&up=12&down=12&living=hide" | py "
ns={n['id']:n for n in d['chart']['nodes']}
print(ns['$JEAN']['given'], ns['$JEAN']['death']['date']['y'], ns['$LOUIS']['given'], ns['$LOUIS'].get('dead'))")" "Jean 2001 Louis True"
check "chart to share: a living partner is hidden too" "$(u GET "$T/chart?root=$PAUL&up=0&down=0&living=hide" | py 'p=d["chart"]["nodes"][0]["partners"][0]; print(repr(p.get("given")), p["surname"], p.get("living"))')" "'' Durand True"
check "chart: generations bounded, bad numbers fall back" "$(u GET "$T/chart?up=999&down=abc" -o /dev/null -w '%{http_code}')" "200"
check "chart: another account gets 404" "$(f5 GET "$T/chart" -o /dev/null -w '%{http_code}')" "404"
check "chart: an administrator too" "$(c GET "$T/chart" -o /dev/null -w '%{http_code}')" "404"
u PUT "$T/share" -d '{"users":["chartbob"]}' >/dev/null
check "chart: a reader of the tree gets it" "$(f5 GET "$T/chart?root=$ZOE&up=12&down=12" | py 'print(len(d["chart"]["nodes"]))')" "9"
c PUT /api/familytree/settings -d '{"off":true}' >/dev/null
check "chart: refused while the app is off" "$(u GET "$T/chart" -o /dev/null -w '%{http_code}')" "403"
c PUT /api/familytree/settings -d '{"off":false}' >/dev/null
u DELETE "$T" >/dev/null
c DELETE /api/users/chartbob >/dev/null
rm -f "$F5"

# The music player lives above the pages: its small bar and the
# lock-screen position are in the interface served by the NAS.
JS=$(curl -sk "$B/" | grep -o '/assets/[^"]*\.js' | head -n1)
check "interface served" "$([ -n "$JS" ] && echo yes)" "yes"
MINI=0
for f in $(curl -sk "$B$JS" | grep -o '[A-Za-z0-9_.-]*\.js' | sort -u | head -n 400) "${JS##*/}"; do
  if curl -sk "$B/assets/$f" | grep -q 'data-mini-player'; then MINI=1; break; fi
done
check "the music player bar is part of the interface" "$MINI" "1"
