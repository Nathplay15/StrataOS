# shellcheck shell=bash
# 0.18.7: the download manager (aria2) runs as strata-dl and downloads into a
# private staging folder; the daemon delivers the complete file into the
# user's folder as that user. A symlink the user planted under the file's
# name (pointing into a share closed to them) is neither followed nor
# replaced. Skipped without Internet access (aria2 and the file are
# downloaded).
section "Download manager (staging, delivery as the user)"
DA=/srv/strata/main/DLA DB=/srv/strata/main/DLB
if ! vm 'curl -sfI -m 20 https://github.com/ >/dev/null && echo up' | grep -q up; then
  echo "  (no Internet access from the VM: download manager checks skipped)"
else
  c POST /api/shares -d "{\"name\":\"DLA\",\"path\":\"$DA\",\"smb\":false,\"permissions\":{\"$USER_NAME\":\"rw\"}}" >/dev/null
  c POST /api/shares -d "{\"name\":\"DLB\",\"path\":\"$DB\",\"smb\":false,\"permissions\":{}}" >/dev/null
  vm "echo precious | sudo tee $DB/VERSION >/dev/null"
  check "download manager installed" "$(job "$(c POST /api/system/components/dl/install)")" "success"
  check "enabled on a share folder" "$(c PUT /api/downloads/settings -d "{\"enabled\":true,\"dir\":\"$DA\",\"maxConcurrent\":2}")" '"ok":true'
  for _ in $(seq 1 20); do [ "$(u GET /api/downloads | py 'print(d["running"])')" = True ] && break; sleep 1; done
  check "aria2 runs as strata-dl" "$(vm 'ps -o user= -C aria2c')" "strata-dl"
  check "its configuration is its own" "$(vm 'sudo stat -c "%U %a" /var/lib/strata-dl/aria2.conf')" "strata-dl 600"
  # The user plants a symlink under the name of the file to come.
  vm "sudo -u $USER_NAME ln -s $DB/VERSION $DA/VERSION"
  check "download added" "$(u POST /api/downloads -d '{"uris":["https://raw.githubusercontent.com/Nathplay15/StrataOS/main/VERSION"]}')" '"added":1'
  for _ in $(seq 1 60); do vm "sudo test -f '$DA/VERSION (2)'" && break; sleep 2; done
  check "delivered next to the planted link, as the user" "$(vm "sudo stat -c %U '$DA/VERSION (2)'; sudo head -c 2 '$DA/VERSION (2)'")" "$USER_NAME
0."
  check "the closed share was not written" "$(vm "sudo cat $DB/VERSION")" "precious"
  check "the planted link left as it was" "$(vm "sudo readlink $DA/VERSION")" "$DB/VERSION"
  check "staging folder removed" "$(vm 'sudo find /srv/strata/main/.strata-dl -mindepth 1 | wc -l')" "0"
  check "queue shows the destination" "$(u GET /api/downloads | py 'print([x["dir"] for x in d["stopped"]])')" "'$DA'"
  check "no write into a share outside the user's" "$(u POST /api/downloads -d "{\"uris\":[\"https://raw.githubusercontent.com/Nathplay15/StrataOS/main/VERSION\"],\"dir\":\"$DB\"}" -o /dev/null -w '%{http_code}')" "403"
  c PUT /api/downloads/settings -d "{\"enabled\":false,\"dir\":\"$DA\"}" >/dev/null
  c POST /api/downloads/purge >/dev/null
  c DELETE /api/shares/DLA >/dev/null
  c DELETE /api/shares/DLB >/dev/null
  vm "sudo rm -rf $DA $DB"
fi
