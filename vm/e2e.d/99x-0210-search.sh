# shellcheck shell=bash
# Search (0.21): Spotlight from macOS on the SMB shares, answered by the
# NAS's Elasticsearch-compatible endpoint (127.0.0.1:9230, root only) from
# the full-text index and the file names, played with Samba's own client
# (mdsearch); Samba keeps out what the account may not open. Then the
# universal search of the interface: the items of the apps (a note) with an
# extract around the word, private to their owner. Spotlight turned off in
# the settings leaves smb.conf and the endpoint quiet.
section "Search: Spotlight from a Mac, universal search"

SP=/srv/strata/main/Photos
WORD=zanzibarlighthouse
check "Samba asks the NAS for Spotlight" "$(vm "sudo testparm -s 2>/dev/null | grep -E 'spotlight backend|elasticsearch:port|spotlight = '" | tr -s ' \t' ' ')" "spotlight backend = elasticsearch"
check "Spotlight is on for the share" "$(vm "sudo testparm -s --section-name=Photos --parameter-name=spotlight 2>/dev/null")" "Yes"
check "the endpoint listens on the loopback only" "$(vm "sudo ss -Hltn 'sport = :9230'" | awk '{print $4}')" "127.0.0.1:9230"

# A file alice wrote over SMB, and one only root may read, in the same share.
vm "printf 'Notes du voyage: le phare %s au loin.\n' $WORD > /tmp/spot.txt; smbclient //localhost/Photos -U '$USER_NAME%$USER_PASS' -c 'put /tmp/spot.txt spotlight-e2e.txt' >/dev/null 2>&1; rm -f /tmp/spot.txt"
vm "echo 'secret $WORD' | sudo tee $SP/spotlight-secret-e2e.txt >/dev/null; sudo chown root:root $SP/spotlight-secret-e2e.txt; sudo chmod 600 $SP/spotlight-secret-e2e.txt; sudo setfacl -b $SP/spotlight-secret-e2e.txt 2>/dev/null"
check "full-text index rebuilt" "$(job "$(c POST /api/files/fulltext/reindex)")" "success"

# The endpoint as Samba queries it (body of Samba 4.22's template).
ESQ="{\"from\":0,\"size\":50,\"_source\":[\"path.real\"],\"query\":{\"bool\":{\"filter\":[{\"prefix\":{\"path.real\":\"$SP/\"}}],\"must\":[{\"query_string\":{\"query\":\"$WORD\",\"fields\":[\"file.filename\",\"content\"]}}]}}}"
check "endpoint: both files for root (Samba filters per user)" "$(vm "sudo curl -s -H 'Content-Type: application/json' -d '$ESQ' http://127.0.0.1:9230/strataos/_search" | py 'print(d["hits"]["total"]["value"], sorted(h["_source"]["path"]["real"].rsplit("/",1)[1] for h in d["hits"]["hits"]))')" "2 ['spotlight-e2e.txt', 'spotlight-secret-e2e.txt']"
check "endpoint: refused to another local account" "$(vm "sudo runuser -u nobody -- curl -s -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' -d '$ESQ' http://127.0.0.1:9230/strataos/_search")" "403"
check "endpoint: nothing outside an SMB share" "$(vm "sudo curl -s -H 'Content-Type: application/json' -d '$(printf %s "$ESQ" | sed "s|$SP/|/etc/|")' http://127.0.0.1:9230/strataos/_search" | py 'print(d["hits"]["total"]["value"])')" "0"

# Spotlight over SMB, as the Finder does it (rpcd_mdssvc → the endpoint).
MD="mdsearch localhost Photos -U '$USER_NAME%$USER_PASS'"
check "Spotlight finds the file by a word inside it" "$(vm "$MD 'kMDItemTextContent==\"$WORD\"' 2>&1")" "spotlight-e2e.txt"
check "Spotlight finds it by its name" "$(vm "$MD 'kMDItemFSName==\"spotlight-e2e*\"' 2>&1")" "spotlight-e2e.txt"
check "Spotlight: any field, as the Finder's search box" "$(vm "$MD '*==\"$WORD*\"cdw' 2>&1")" "spotlight-e2e.txt"
check "Spotlight keeps out the file alice may not open" "$(vm "$MD 'kMDItemTextContent==\"$WORD\"' 2>&1" | grep -c spotlight-secret)" "0"

# Universal search of the interface: file contents and app items.
check "content search with an extract" "$(u GET "/api/files/fulltext?q=$WORD" | py 'h=[x for x in d["hits"] if x["name"]=="spotlight-e2e.txt"]; print(len(h), "phare" in h[0]["snippet"] if h else "-")')" "1 True"
NID=$(u POST /api/notes -d "{\"title\":\"Voyage e2e\",\"body\":\"Réserver le bateau pour voir le phare $WORD en juillet\"}" | py 'print(d.get("id",""))')
check "note created" "$(printf %s "$NID" | wc -c | tr -d ' ')" "16"
check "the note is found among the apps, with its extract" "$(u GET "/api/search/apps?q=$WORD" | py 'h=[x for x in d["hits"] if x["app"]=="notes"]; print(len(h), h[0]["title"] if h else "-", h[0]["id"] if h else "-")')" "1 Voyage e2e $NID"
check "accents and case do not matter" "$(u GET "/api/search/apps?q=VOYAGÉ" | py 'print(len([x for x in d["hits"] if x["id"]=="'"$NID"'"]))')" "1"
check "someone else does not find a private note" "$(c GET "/api/search/apps?q=$WORD" | py 'print(len([x for x in d["hits"] if x["app"]=="notes"]))')" "0"
check "too short a search is refused" "$(u GET "/api/search/apps?q=a" -o /dev/null -w '%{http_code}')" "400"

# Spotlight turned off: out of smb.conf, the endpoint answers 503.
check "Spotlight turned off" "$(c GET /api/settings | py 'd["spotlightOff"]=True; print(json.dumps(d))' | c PUT /api/settings -d @- -o /dev/null -w '%{http_code}')" "200"
check "out of smb.conf" "$(vm "sudo testparm -s 2>/dev/null | grep -c -E 'spotlight|elasticsearch'" | tr -d ' ')" "0"
check "the endpoint says it is off" "$(vm "sudo curl -s -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' -d '$ESQ' http://127.0.0.1:9230/strataos/_search")" "503"
c GET /api/settings | py 'd.pop("spotlightOff",None); print(json.dumps(d))' | c PUT /api/settings -d @- >/dev/null
check "Spotlight on again" "$(vm "sudo testparm -s 2>/dev/null | grep -c 'spotlight backend = elasticsearch'" | tr -d ' ')" "1"

# Clean up.
u DELETE "/api/notes/$NID" >/dev/null
vm "smbclient //localhost/Photos -U '$USER_NAME%$USER_PASS' -c 'del spotlight-e2e.txt' >/dev/null 2>&1; sudo rm -f $SP/spotlight-secret-e2e.txt"
