# shellcheck shell=bash
# New desktop layout (0.23, shell): icon groups, icons removed from the
# desktop, widget size and pin, top-bar items and the fit of an uploaded
# wallpaper in /api/me/desktop (validation, partial updates, per user), the
# new widget and wallpaper ids, and the configuration backup carrying them.
# The screens themselves are checked by the browser tests (uxc-menu.cjs:
# the first top-bar button opens the apps, six places in simple mode).
section "New desktop layout 0.23: groups, widgets, top bar"

check "defaults: Family group, nothing removed, no clock" "$(u GET /api/me/desktop | py 'print(d["groups"], d["hidden"], d["widgetOpts"], d["bar"], repr(d["wallpaperFit"]))')" "None [] {} {} ''"
check "groups saved" "$(u PUT /api/me/desktop -d '{"groups":[{"id":"family","name":"","apps":["notes","lists"]},{"id":"g1","name":"Media","apps":["music","custom-jellyfin"]}],"icons":{"group:g1":[0,2]}}'; u GET /api/me/desktop | py 'print([(g["id"], g["name"], g["apps"]) for g in d["groups"]], d["icons"])')" "[('family', '', ['notes', 'lists']), ('g1', 'Media', ['music', 'custom-jellyfin'])] {'group:g1': [0, 2]}"
check "extras saved" "$(u PUT /api/me/desktop -d '{"hidden":["terminal"],"widgetOpts":{"device":{"size":"l","pinned":true},"photos":{}},"bar":{"clock":true,"gauges":false},"widgets":["start","device","activity","photos"]}'; u GET /api/me/desktop | py 'print(d["hidden"], d["widgetOpts"], d["bar"], d["widgets"])')" "['terminal'] {'device': {'size': 'l', 'pinned': True}} {'clock': True, 'gauges': False} ['start', 'device', 'activity', 'photos']"
check "partial update keeps the groups" "$(u PUT /api/me/desktop -d '{"accent":"#16a34a"}'; u GET /api/me/desktop | py 'print(len(d["groups"]), d["hidden"])')" "2 ['terminal']"
check "new wallpapers accepted" "$(u PUT /api/me/desktop -d '{"wallpaper":"mist"}'; u PUT /api/me/desktop -d '{"wallpaper":"lagoon"}'; u GET /api/me/desktop | py 'print(d["wallpaper"])')" "lagoon"
check "icon in two groups refused" "$(u PUT /api/me/desktop -d '{"groups":[{"id":"a","name":"","apps":["notes"]},{"id":"b","name":"","apps":["notes"]}]}')" "in two groups"
check "bad group id refused" "$(u PUT /api/me/desktop -d '{"groups":[{"id":"../x","name":"","apps":[]}]}')" "invalid group id"
check "unknown top-bar item refused" "$(u PUT /api/me/desktop -d '{"bar":{"weather":true}}')" "unknown top bar item"
check "bad widget size refused" "$(u PUT /api/me/desktop -d '{"widgetOpts":{"device":{"size":"xl"}}}')" "invalid widget size"
check "bad wallpaper fit refused" "$(u PUT /api/me/desktop -d '{"wallpaperFit":"stretch"}')" "invalid wallpaper fit"
check "other accounts keep their defaults" "$(c GET /api/me/desktop | py 'print(d["groups"], d["hidden"])')" "None []"
check "groups emptied" "$(u PUT /api/me/desktop -d '{"groups":[]}'; u GET /api/me/desktop | py 'print(d["groups"])')" "[]"
check "back to the default group" "$(u PUT /api/me/desktop -d '{"groups":null}'; u GET /api/me/desktop | py 'print(d["groups"])')" "None"

# The configuration backup carries them (readable part, no passphrase needed).
u PUT /api/me/desktop -d '{"groups":[{"id":"g1","name":"Media","apps":["music"]}],"bar":{"clock":true},"wallpaperFit":"fit"}' >/dev/null
check "exported with the configuration" "$(c GET /api/config/export | py "p=[x for x in d['config'].get('desktop') or [] if x['user']=='$USER_NAME']; print(p[0].get('groups'), p[0].get('topBar'), p[0].get('wallpaperFit')) if p else print('missing')")" "[{'id': 'g1', 'name': 'Media', 'apps': ['music']}] {'clock': True} fit"

u PUT /api/me/desktop -d '{"groups":null,"hidden":[],"widgetOpts":{},"bar":{},"wallpaperFit":"","widgets":null,"accent":"","wallpaper":"","icons":{}}' >/dev/null
check "reset" "$(u GET /api/me/desktop | py 'print(d["groups"], d["hidden"], d["widgetOpts"], d["bar"], d["widgets"])')" "None [] {} {} None"
