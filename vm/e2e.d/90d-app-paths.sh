# App Center folders (F6 of the 0.15.6 walkthrough): the default folders of
# an app are on the first data volume, not on /srv/strata of the system disk;
# a folder to expose (all the volumes) stays /srv/strata. No Docker needed.
section "App Center folders on a data volume"
APPS=$(c GET /api/apps)
ROOT=$(echo "$APPS" | py 'print(d.get("dataRoot",""))')
check "data root is the first data volume" "$ROOT" "/srv/strata/main"
check "Jellyfin config on the volume" "$(echo "$APPS" | py "a=[a for a in d['apps'] if a['id']=='jellyfin'][0]; print({v['key']: v['default'] for v in a['vars'] if v['type']=='path'})")" "'CONFIG_DIR': '/srv/strata/main/apps/jellyfin/config'"
# A Media shared folder (002-zfs: tank/media) is what media apps propose
# (0.19); without one, a media folder on the first data volume.
MEDIA=$(c GET /api/shares | py 'print(([s["path"] for s in d if s["name"].lower()=="media" and not s.get("encrypted")] or ["'"$ROOT"'/media"])[0])')
check "Jellyfin media: the Media shared folder, else on the volume" "$(echo "$APPS" | py "a=[a for a in d['apps'] if a['id']=='jellyfin'][0]; print([v['default'] for v in a['vars'] if v['key']=='MEDIA_DIR'])")" "['$MEDIA']"
check "no app folder left on the system disk" "$(echo "$APPS" | py "print(sorted({v['default'] for a in d['apps'] for v in a['vars'] if v['type']=='path' and v['default'].startswith('/srv/strata/') and not v['default'].startswith('$ROOT/') and v['default'] != '$MEDIA' and not v['default'].startswith('$MEDIA/')}))")" "[]"
check "folder to expose stays the whole storage" "$(echo "$APPS" | py "a=[a for a in d['apps'] if a['id']=='filebrowser'][0]; print([v['default'] for v in a['vars'] if v['key']=='ROOT_DIR'])")" "['/srv/strata']"
check "volumes offered to the folder picker" "$(c GET /api/storage/locations | py 'print([l["path"] for l in d])')" "/srv/strata/main"
