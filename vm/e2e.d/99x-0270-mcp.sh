# shellcheck shell=bash
# MCP server (0.27): an AI client asks nas_overview first and gets the real
# state of the NAS, the same as the API behind the interface: the volumes,
# the RAID arrays and their health, the ZFS pool of 002, a shared folder
# created here with its protocols, the app of 001 running. A regular user's
# token sees its own shares and gets the administrator sections as "not
# available"; an administrator's token without the admin scope acts as a
# user too. No credential comes out. A write tool (check_updates) waits for
# the approval of a person, then runs. Tokens and share removed at the end.
section "MCP: the AI client sees the real state of the NAS"

MCPH=$(mktemp)
# mcp_init <token>: opens an MCP session, prints its id.
mcp_init() {
  curl -s -D "$MCPH" -o /dev/null -X POST "$B/api/mcp" -H "Authorization: Bearer $1" \
    -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
    -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"e2e","version":"0"}}}'
  local sid; sid=$(grep -i '^mcp-session-id:' "$MCPH" | tr -d '\r' | awk '{print $2}')
  curl -s -o /dev/null -X POST "$B/api/mcp" -H "Authorization: Bearer $1" -H "Mcp-Session-Id: $sid" \
    -H 'Mcp-Protocol-Version: 2025-06-18' -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
    -d '{"jsonrpc":"2.0","method":"notifications/initialized"}'
  echo "$sid"
}
# mcp_tool <token> <session> <tool> [arguments JSON]: prints the tool's
# text, prefixed with "ERROR " when the tool reports an error.
mcp_tool() {
  local body args=${4:-}
  [ -n "$args" ] || args='{}'
  body=$(python3 -c 'import json,sys; print(json.dumps({"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":sys.argv[1],"arguments":json.loads(sys.argv[2])}}))' "$3" "$args")
  curl -s -X POST "$B/api/mcp" -H "Authorization: Bearer $1" -H "Mcp-Session-Id: $2" \
    -H 'Mcp-Protocol-Version: 2025-06-18' -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' -d "$body" |
    python3 -c '
import json, sys
raw = sys.stdin.read()
# Streamable HTTP: a JSON body or server-sent events ("data: {...}").
msgs = [l[5:].strip() for l in raw.splitlines() if l.startswith("data:")] or [raw]
for m in msgs:
    try:
        d = json.loads(m)
    except ValueError:
        continue
    if "result" in d:
        r = d["result"]
        print(("ERROR " if r.get("isError") else "") + "".join(c.get("text", "") for c in r.get("content", [])))
        sys.exit()
    if "error" in d:
        print("RPCERROR " + json.dumps(d["error"])); sys.exit()
print("NOANSWER " + raw[:300])'
}
mk_token() { # mk_token <c|u> <password> <scopes JSON>: prints "<token> <id>"
  "$1" POST /api/me/tokens -d "{\"name\":\"mcp-e2e-$RANDOM\",\"scopes\":$3,\"password\":\"$2\"}" | py 'print(d["token"], d["view"]["id"])'
}

read -r ATOK AID <<<"$(mk_token c "$ADMIN_PASS" '["mcp","admin","write"]')"
read -r AMTOK AMID <<<"$(mk_token c "$ADMIN_PASS" '["mcp"]')"
read -r UTOK UID2 <<<"$(mk_token u "$USER_PASS" '["mcp"]')"
check "three MCP tokens" "$(printf '%s %s %s' "$ATOK" "$AMTOK" "$UTOK" | grep -o 'stt_' | wc -l)" "3"

# A shared folder to find in the overview: SMB and NFS, alice may read it.
body=$(python3 -c "import json; print(json.dumps({'name':'McpE2E','path':'/srv/strata/main/McpE2E','description':'e2e 0.27','smb':True,'nfs':True,'nfsClients':'192.0.2.0/24','nfsOptions':'','guest':False,'browseable':True,'recycleBin':False,'timeMachine':False,'permissions':{'$USER_NAME':'ro'}}))")
check "shared folder McpE2E created" "$(c POST /api/shares -d "$body" | py 'print("error: "+str(d) if isinstance(d,dict) and d.get("error") else "created")')" "created"

ASID=$(mcp_init "$ATOK")
check "an MCP session opens" "$(printf %s "$ASID" | wc -c | awk '{print ($1 > 8)}')" "1"
OV=$(mcp_tool "$ATOK" "$ASID" nas_overview)
printf '%s' "$OV" >"$TMP/mcp-overview.json"
check "nas_overview answers JSON" "$(py 'print("access" in d, "storage" in d, "shares" in d)' <"$TMP/mcp-overview.json" 2>&1)" "True True True"
check "…as an administrator" "$(py 'print(d["access"]["administrator"], d.get("notAvailable", {}))' <"$TMP/mcp-overview.json")" "True {}"

# The storage as the API shows it.
WANT=$(c GET /api/storage/volumes | py 'print(" ".join(sorted(v["name"] for v in d)))')
check "every volume in the overview" "$(py 'print(" ".join(sorted(v["name"] for v in d["storage"]["volumes"] if v.get("kind") != "zfs")))' <"$TMP/mcp-overview.json")" "$WANT"
WANT=$(c GET /api/storage/raid | py 'print(" ".join(sorted(a["name"]+":"+a["level"]+":"+a["health"] for a in d)))')
check "every RAID array, level and health" "$(py 'print(" ".join(sorted(a["name"]+":"+a["level"]+":"+a["health"] for a in d["storage"]["raidArrays"])))' <"$TMP/mcp-overview.json")" "$WANT"
WANT=$(c GET /api/storage/zfs | py 'print(" ".join(sorted(p["name"]+":"+p["health"] for p in d["pools"])))')
check "the ZFS pools and their health" "$(py 'print(" ".join(sorted(p["name"]+":"+p["health"] for p in d["storage"].get("zfsPools", []))))' <"$TMP/mcp-overview.json")" "$WANT"
check "…with the pool of 002" "$WANT" "tank:ONLINE"
check "the disks counted" "$(py 'print(d["storage"]["disks"]["count"])' <"$TMP/mcp-overview.json")" "$(c GET /api/storage/disks | py 'print(len(d))')"
check "the share with its protocols" "$(py 'print([(s["protocols"]) for s in d["shares"] if s["name"]=="McpE2E"])' <"$TMP/mcp-overview.json")" "[['SMB', 'NFS']]"
# The app of 001, running.
RUN=$(c GET /api/docker/stacks | py 'print(" ".join(sorted(s["name"] for s in d if s["status"]=="running")))')
check "an app is running (001)" "$(printf %s "$RUN" | wc -w | awk '{print ($1 > 0)}')" "1"
check "the running apps in the overview" "$(py 'print(" ".join(sorted(a["stack"] for a in d["apps"]["installed"] if a["status"]=="running")))' <"$TMP/mcp-overview.json")" "$RUN"
check "services, updates, tasks, backups, security" "$(py 'print(all(k in d for k in ("services","updates","tasks","backups","security","fileServices")))' <"$TMP/mcp-overview.json")" "True"
check "the running version" "$(py 'print(d["updates"]["strataos"]["running"])' <"$TMP/mcp-overview.json")" "$(c GET /api/system/info | py 'print(d["version"])')"
check "no credential in the overview" "$(grep -c -e "$ADMIN_PASS" -e 'stt_' -e 'PRIVATE KEY' "$TMP/mcp-overview.json")" "0"

# Focused tools and their filters.
ARR=$(c GET /api/storage/raid | py 'print(d[0]["name"] if d else "")')
check "storage_status on one array" "$(mcp_tool "$ATOK" "$ASID" storage_status "{\"name\":\"$ARR\"}" | py 'print([a["name"] for a in d["raidArrays"]], "volumes" in d)')" "['$ARR'] True"
check "list_shares on one share" "$(mcp_tool "$ATOK" "$ASID" list_shares '{"name":"McpE2E"}' | py 'print([s["name"] for s in d["shares"]], d["shares"][0]["nfsClients"])')" "['McpE2E'] 192.0.2.0/24"
check "list_services" "$(mcp_tool "$ATOK" "$ASID" list_services '{"name":"smbd"}' | py 'print([s["unit"] for s in d["services"]])')" "smbd.service"
check "network_status masks nothing it should show" "$(mcp_tool "$ATOK" "$ASID" network_status | py 'print("network" in d)')" "True"
check "users_and_groups without secrets" "$(mcp_tool "$ATOK" "$ASID" users_and_groups | grep -c -i -e 'totpSecret' -e 'passwordHash' -e '\$2a\$' -e 'argon2')" "0"
check "read_system_logs" "$(mcp_tool "$ATOK" "$ASID" read_system_logs '{"unit":"strata.service","lines":5}' | py 'print(len(d["logs"]) > 0)')" "True"

# A regular user's token: its own view, the rest not available.
USID=$(mcp_init "$UTOK")
UO=$(mcp_tool "$UTOK" "$USID" nas_overview)
check "a user's overview is a user's" "$(printf %s "$UO" | py 'print(d["access"]["administrator"], "McpE2E" in [s["name"] for s in d["shares"]], "administrator only" in d["notAvailable"].get("storage.raid",""))')" "False True True"
check "…without the backups or the apps" "$(printf %s "$UO" | py 'print("backups" in d, "apps" in d)')" "False False"
check "an administrator tool refused to a user" "$(mcp_tool "$UTOK" "$USID" list_services)" "ERROR Administrator only"
# An administrator's token without the admin scope acts as a user.
MSID=$(mcp_init "$AMTOK")
check "admin without the admin scope: a user's view" "$(mcp_tool "$AMTOK" "$MSID" nas_overview | py 'print(d["access"]["administrator"])')" "False"

# A write tool: a request, a person's approval, then it runs.
R=$(mcp_tool "$ATOK" "$ASID" check_updates)
check "check_updates asks for approval" "$R" "APPROVAL REQUIRED"
CFM=$(printf %s "$R" | grep -o 'cfm_[0-9a-f_]*' | head -1)
check "…not before it is approved" "$(mcp_tool "$ATOK" "$ASID" check_updates "{\"confirmToken\":\"$CFM\"}")" "not approved yet"
check "the request on the Assistant page" "$(c GET /api/assistant/approvals | py "print([x['summary'] for x in d if x['id']=='$CFM'])")" "['Check for updates']"
c POST "/api/assistant/approvals/$CFM" -d '{"approve":true}' >/dev/null
R=$(mcp_tool "$ATOK" "$ASID" check_updates "{\"confirmToken\":\"$CFM\"}")
check "approved: the update check runs" "$(job "$R")" "success"

c DELETE /api/shares/McpE2E >/dev/null
c DELETE "/api/me/tokens/$AID" >/dev/null
c DELETE "/api/me/tokens/$AMID" >/dev/null
u DELETE "/api/me/tokens/$UID2" >/dev/null
check "tokens revoked: MCP refused" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$B/api/mcp" -H "Authorization: Bearer $ATOK" -H 'Content-Type: application/json' -d '{}')" "401"
vm "sudo rm -rf /srv/strata/main/McpE2E"
rm -f "$MCPH"
