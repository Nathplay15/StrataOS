# shellcheck shell=bash
# 0.17: Android apps (Waydroid, experimental). The VM has no GPU and no
# TV, and Waydroid is not installed here (it downloads about 1 GB): the
# prerequisites must be reported as they really are, the install refused
# first when the hardware cannot, the Android entries handled, and APK files
# of the NAS checked and queued.

section "Android apps (experimental): prerequisites"
# An experimental feature (0.27): turned on here, off again at the end.
c PUT /api/ui/experimental -d '{"enabled":true}' >/dev/null
check "off by default, not in the catalog" "$(c GET /api/system/hdmi/apps | py 'print(d["android"]["enabled"], "android" in [a["id"] for a in d["catalog"]])')" "False False"
check "turned on" "$(c PUT /api/system/hdmi/apps -d '{"android":true}' >/dev/null; c GET /api/system/hdmi/apps | py 'print(d["android"]["enabled"], "android" in [a["id"] for a in d["catalog"]])')" "True True"
check "every prerequisite listed" "$(c GET /api/system/hdmi/apps | py 'print([x["id"] for x in d["android"]["checks"]])')" "['arch', 'memory', 'binder', 'waydroid', 'compositor', 'image', 'gpu']"
check "Waydroid, the compositor and the image reported missing" "$(c GET /api/system/hdmi/apps | py 'm={x["id"]:x["ok"] for x in d["android"]["checks"]}; print(m["waydroid"], m["compositor"], m["image"], d["android"]["ready"])')" "False False False False"
check "64-bit processor seen" "$(c GET /api/system/hdmi/apps | py 'x=[x for x in d["android"]["checks"] if x["id"]=="arch"][0]; print(x["ok"], x["detail"], x["hardware"])')" "True amd64 True"
MEM=$(vm "awk '/^MemTotal:/ {printf \"%.1f\", \$2/1e6}' /proc/meminfo")
check "memory read from the system" "$(c GET /api/system/hdmi/apps | py 'print([x["detail"] for x in d["android"]["checks"] if x["id"]=="memory"])')" "['$MEM']"
BINDER=$(vm 'if grep -qw binder /proc/filesystems || find /lib/modules/$(uname -r) -name "binder_linux.ko*" 2>/dev/null | grep -q .; then echo True; else echo False; fi')
check "binder support as the kernel has it ($BINDER)" "$(c GET /api/system/hdmi/apps | py 'print([x["ok"] for x in d["android"]["checks"] if x["id"]=="binder"])')" "[$BINDER]"
check "no GPU in the VM: advice only" "$(c GET /api/system/hdmi/apps | py 'print([x["ok"] for x in d["android"]["checks"] if x["id"]=="gpu"])')" "[False]"
REFUSAL=$(c GET /api/system/hdmi/apps | py 'print(d["android"]["refusal"])')
if [ -n "$REFUSAL" ]; then
  check "install refused first, with the reason" "$(c POST /api/system/components/android/install -w ' %{http_code}' | tr -d '\n')" "$REFUSAL\"} 409"
  check "nothing installed" "$(c GET /api/system/components | py 'print(d["android"])')" "False"
else
  ok "hardware able to run Android (install not run in the VM: about 1 GB)"
fi
check "members cannot install it" "$(u POST /api/system/components/android/install -o /dev/null -w '%{http_code}')" "403"

section "Android apps (experimental): the row and APK files"
check "Android in the row" "$(c PUT /api/system/hdmi/apps -d '{"row":[{"id":"youtube"},{"id":"android"},{"id":"android:org.fdroid.fdroid"}]}' | py 'print([a["id"] for a in d["row"]])')" "['youtube', 'android', 'android:org.fdroid.fdroid']"
check "not installed: said" "$(c GET /api/system/hdmi/apps | py 'print([a["missing"] for a in d["row"] if a["id"]=="android"])')" "['install']"
check "the runner would start cage with Waydroid's interface" "$(c GET /api/system/hdmi/apps/android/command | py 'print(" ".join(d["args"]), d["user"])')" "cage -d -s -- waydroid show-full-ui strata-kiosk"
check "one Android app opens after the session starts" "$(c GET /api/system/hdmi/apps/android:org.fdroid.fdroid/command | py 'print(d["files"]["then"])')" "waydroid app launch org.fdroid.fdroid"
c PUT /api/system/hdmi -d '{"enabled":true}' >/dev/null
for _ in $(seq 1 20); do vm 'sudo test -S /run/strata-hdmi/control.sock' && break; sleep 0.5; done
check "launch without Waydroid: a plain answer" "$(c POST /api/hdmi/apps/launch -d '{"id":"android"}' | tr -d '\n')" "Android apps are not installed"
check "the menu was not stopped for nothing" "$(vm 'systemctl is-active strataos-hdmi.service')" "active"
c PUT /api/system/hdmi -d '{"enabled":false}' >/dev/null
APK=/srv/strata/main/Apk170
check "share for the APK files" "$(c POST /api/shares -d "{\"name\":\"Apk170\",\"path\":\"$APK\",\"smb\":true,\"permissions\":{}}")" '"name":"Apk170"'
vm "sudo sh -c 'printf notazip > $APK/fake.apk; printf x > $APK/notes.txt'"
python3 -c 'import sys, zipfile; zipfile.ZipFile(sys.argv[1], "w").writestr("AndroidManifest.xml", "x")' "$TMP/app.apk"
./vm/vm.sh ssh "sudo tee $APK/app.apk >/dev/null" < "$TMP/app.apk" 2>/dev/null
check "only .apk files" "$(c POST /api/system/hdmi/android/apk -d "{\"path\":\"$APK/notes.txt\"}" -w ' %{http_code}' | tr -d '\n')" "choose an .apk file\"} 400"
check "a file that is not an APK" "$(c POST /api/system/hdmi/android/apk -d "{\"path\":\"$APK/fake.apk\"}" -w ' %{http_code}' | tr -d '\n')" "not an Android app (APK)\"} 400"
check "a path outside the shares" "$(c POST /api/system/hdmi/android/apk -d '{"path":"/etc/shadow.apk"}' -o /dev/null -w '%{http_code}')" "40"
check "an APK queued for the next Android start" "$(c POST /api/system/hdmi/android/apk -d "{\"path\":\"$APK/app.apk\"}")" '"queued":true'
check "queue private to root" "$(vm 'sudo stat -c "%a %U" /var/lib/strata/waydroid/apk-queue; sudo sh -c "stat -c %a /var/lib/strata/waydroid/apk-queue/*.apk"' | tr '\n' ' ')" "700 root 600"
check "members cannot queue APKs" "$(u POST /api/system/hdmi/android/apk -d "{\"path\":\"$APK/app.apk\"}" -o /dev/null -w '%{http_code}')" "403"
check "turned off: Android leaves the TV" "$(c PUT /api/system/hdmi/apps -d '{"android":false}' >/dev/null; u GET /api/tv/apps | py 'print([a["id"] for a in d["row"]])')" "['youtube']"
check "turned off: APK files refused" "$(c POST /api/system/hdmi/android/apk -d "{\"path\":\"$APK/app.apk\"}" -w ' %{http_code}' | tr -d '\n')" "Android apps are turned off (TV settings)\"} 409"
c DELETE /api/shares/Apk170 >/dev/null
vm "sudo rm -rf /srv/strata/main/Apk170 /var/lib/strata/waydroid"
c PUT /api/system/hdmi/apps -d '{"row":[{"id":"youtube"}]}' >/dev/null
check "experimental features off again" "$(c PUT /api/ui/experimental -d '{"enabled":false}' | py 'print(d["experimental"])')" "False"
