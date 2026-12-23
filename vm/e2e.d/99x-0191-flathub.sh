# shellcheck shell=bash
# 0.19.1, apps from Flathub on the TV: the "flatpak" component (Flatpak
# from Debian, then the Flathub remote added by StrataOS with the signing
# key it ships, fingerprint checked), the refusal to install anything while
# the signature check is off and its repair, the curated list (closed-
# source apps marked), the permissions said plainly (read from Flathub
# before installing), simple mode limited to the list, advanced mode
# searching all of Flathub, the TV's store and kids profiles.
# Needs Internet (Debian, dl.flathub.org). Installing a real app downloads
# a runtime of several hundred MB: only with FLATHUB_E2E_APP=<curated id>
# (e.g. org.supertuxproject.SuperTux).

section "Apps from Flathub (TV)"
check "listed, not installed yet" "$(c GET /api/system/hdmi/flatpak | py 'print(d["installed"], d["supported"], d["remote"]["problem"], len(d["apps"]) >= 10)')" "False True missing True"
check "nothing installed without Flatpak" "$(c POST /api/system/hdmi/flatpak/apps/org.videolan.VLC/install -d '{}' -w ' %{http_code}')" "409"
check "component installed, Flathub added" "$(job "$(c POST /api/system/components/flatpak/install)")" "success"
check "component listed" "$(c GET /api/system/components | py 'print(d["flatpak"])')" "True"
check "Flathub verified with the pinned key" "$(c GET /api/system/hdmi/flatpak | py 'print(d["installed"], d["remote"]["verified"], d["fingerprint"])')" "True True 6E5C05D979C76DAF93C081354184DD4D907A7CAE"
check "the remote as Flatpak sees it" "$(vm 'flatpak remotes --system --columns=name,url,options' | grep -c 'flathub.*https://dl.flathub.org/repo/')" "1"
check "closed-source apps marked" "$(c GET /api/system/hdmi/flatpak | py 'a={x["id"]: x for x in d["apps"]}; print(a["com.spotify.Client"]["proprietary"], a["com.valvesoftware.SteamLink"]["proprietary"], a["tv.kodi.Kodi"]["proprietary"], a["net.supertuxkart.SuperTuxKart"]["kids"])')" "True True False True"
check "Kodi's permissions, from Flathub" "$(c GET /api/system/hdmi/flatpak/apps/tv.kodi.Kodi/permissions | py 'print("internet" in d["items"], "sound" in d["items"])')" "True True"

# Signatures off: nothing installed, then repaired.
vm "sudo flatpak remote-modify --system --no-gpg-verify flathub"
check "signature check off is seen" "$(c GET /api/system/hdmi/flatpak | py 'print(d["remote"]["verified"], d["remote"]["problem"])')" "False gpg"
check "no install while it is off" "$(c POST /api/system/hdmi/flatpak/apps/org.videolan.VLC/install -d '{}')" "signature check is not set up"
check "Set up Flathub repairs it" "$(job "$(c POST /api/system/hdmi/flatpak/remote)")" "success"
check "verified again" "$(c GET /api/system/hdmi/flatpak | py 'print(d["remote"]["verified"])')" "True"

# Simple mode: the curated list only; advanced mode: all of Flathub.
c PUT /api/ui/level -d '{"level":"simple"}' >/dev/null
check "simple mode: no app outside the list" "$(c POST /api/system/hdmi/flatpak/apps/org.gnome.Calculator/install -d '{}' -w ' %{http_code}')" "403"
check "simple mode: no search of all of Flathub" "$(c GET '/api/system/hdmi/flatpak/search?q=calc' -o /dev/null -w '%{http_code}')" "403"
c PUT /api/ui/level -d '{"level":"advanced"}' >/dev/null
check "advanced mode: Flathub's AppStream searched" "$(c GET '/api/system/hdmi/flatpak/search?q=calculator' | py 'print(d["total"] > 1000, any(a["id"] == "org.gnome.Calculator" for a in d["apps"]))')" "True True"
check "members cannot install" "$(u POST /api/system/hdmi/flatpak/apps/org.videolan.VLC/install -d '{}' -o /dev/null -w '%{http_code}')" "403"

# The TV's store and kids profiles.
vm "sudo sh -c 'test -s /var/lib/strata/hdmi.token || (od -An -tx1 -N32 /dev/urandom | tr -d \" \n\" > /var/lib/strata/hdmi.token; chmod 600 /var/lib/strata/hdmi.token)'"
c PUT /api/system/hdmi -d "{\"account\":\"$USER_NAME\"}" >/dev/null
fhg() { vm "T=\$(sudo cat /var/lib/strata/hdmi.token); curl -sk -H \"Authorization: Bearer hdmi:\$T\" 'https://127.0.0.1:7443$1'"; }
check "the TV's store lists the apps from Flathub" "$(fhg /api/tv/apps | py 'a=[x for x in d["catalog"] if x["kind"] == "flatpak"]; k=[x for x in a if x["id"] == "flatpak:tv.kodi.Kodi"][0]; print(len(a) >= 10, k["group"], k["missing"], k["tvInstall"])')" "True flathub flatpak True"
check "the TV reads an app's permissions" "$(fhg /api/tv/flatpak/tv.kodi.Kodi/permissions | py 'print("internet" in d["items"])')" "True"
check "a kids profile cannot have VLC" "$(c POST /api/system/hdmi/profiles -d '{"name":"Zoé","kids":true,"maxAge":8,"apps":["flatpak:org.videolan.VLC"]}')" "not suitable for a kids profile"
ZOE=$(c POST /api/system/hdmi/profiles -d '{"name":"Zoé","kids":true,"maxAge":8,"apps":["flatpak:net.supertuxkart.SuperTuxKart"]}' | py 'print(d["id"])')
check "SuperTuxKart may be a child's" "$(c GET /api/system/hdmi/profiles | py 'print([p["apps"] for p in d["profiles"] if p["name"] == "Zoé"])')" "[['flatpak:net.supertuxkart.SuperTuxKart']]"
check "TV installs can be turned off" "$(c PUT /api/system/hdmi/flatpak -d '{"tv":false}'; fhg /api/tv/apps | py 'print([x["tvInstall"] for x in d["catalog"] if x["id"] == "flatpak:tv.kodi.Kodi"])')" "[False]"
c PUT /api/system/hdmi/flatpak -d '{"tv":true,"auto":true}' >/dev/null
c DELETE "/api/system/hdmi/profiles/$ZOE" >/dev/null

if [ -n "${FLATHUB_E2E_APP:-}" ]; then
  A=$FLATHUB_E2E_APP
  check "$A installed from Flathub, put in the row" "$(job "$(c POST "/api/system/hdmi/flatpak/apps/$A/install" -d '{"row":true}')"; c GET /api/system/hdmi/flatpak | py "print([(x['installed'], x['inRow'], x['origin']) for x in d['apps'] if x['id'] == '$A'])")" "[(True, True, 'flathub')]"
  check "signed by Flathub's key" "$(vm "flatpak info --system $A" | grep -ci 'origin: *flathub')" "1"
  check "what the TV starts" "$(c GET "/api/system/hdmi/apps/flatpak:$A/command" | py 'print(d["kind"], d["args"][-2])')" "flatpak $A"
  check "updates checked" "$(c POST /api/system/hdmi/flatpak/check | py 'print(repr(d["error"]))')" "''"
  check "removed" "$(job "$(c DELETE "/api/system/hdmi/flatpak/apps/$A")")" "success"
  check "out of the row" "$(c GET /api/system/hdmi/apps | py "print('flatpak:$A' in [r['id'] for r in d['row']])")" "False"
fi
c PUT /api/system/hdmi -d '{"enabled":false,"account":"","remote":[]}' >/dev/null
