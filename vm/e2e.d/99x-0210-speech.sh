# shellcheck shell=bash
# 0.21: speech to text finished. The models offered (with their memory
# need and SHA-256), the settings (language, subtitle format, background
# work) validated and kept by the configuration backup, a WebVTT subtitle
# file written for a video, the transcript with its timed lines for the
# players, the background work transcribing a voice-note folder by itself,
# and a model in use that cannot be removed. Speech to text is installed by
# 99i (same shard), else here; skipped without Internet access.

section "Speech to text (0.21)"
# What the model heard of "The lighthouse keeper rang the bell at noon"
# (espeak-ng's synthetic voice): letters only, so "light house" counts, and
# at least three of the four content words. The words vary with the
# processor: whisper.cpp's portable build picks a CPU backend per
# instruction set (AVX2, AVX-512…), whose rounding differs, and on CI's
# processors the small model wrote "light house keeper and vermel at noon".
heard() { python3 -I -c '
import re, sys
t = re.sub("[^a-z]", "", sys.stdin.read().lower())
n = sum(w in t for w in ("lighthouse", "keeper", "bell", "noon"))
print("heard" if n >= 3 else "not heard: " + t[:200])'; }
check "four models with memory and fingerprint" "$(c GET /api/stt | py 'print(sorted(m["id"] for m in d["models"]), all(m["ram"] > 0 and len(m["sha256"]) == 64 for m in d["models"]))')" "['best', 'better', 'fast', 'tiny'] True"
check "languages offered to administrators" "$(c GET /api/stt | py 'print("fr" in d["languages"], "background" in d)')" "True True"
check "members do not see the settings" "$(u GET /api/stt | py 'print("settings" in d, "background" in d)')" "False False"
check "unknown language refused" "$(c PUT /api/stt/settings -d '{"language":"xx"}' -o /dev/null -w 'code %{http_code}')" "code 400"
check "unknown format refused" "$(c PUT /api/stt/settings -d '{"format":"ass"}' -o /dev/null -w 'code %{http_code}')" "code 400"
check "folder outside the storage refused" "$(c PUT /api/stt/settings -d '{"voiceFolders":["/etc"]}' -o /dev/null -w 'code %{http_code}')" "code 400"
check "member cannot change the settings" "$(u PUT /api/stt/settings -d '{}' -o /dev/null -w 'code %{http_code}')" "code 403"
if [ "$(c GET /api/stt | py 'print(d["installed"])')" != "True" ]; then
  if vm 'curl -sfI -m 20 https://huggingface.co/ >/dev/null && curl -sfI -m 20 https://github.com/ >/dev/null && echo up' | grep -q up; then
    check "speech to text installed" "$(job "$(c POST /api/stt/install -d '{"model":"fast"}')")" "success"
  fi
fi
if [ "$(c GET /api/stt | py 'print(d["installed"])')" != "True" ]; then
  echo "  (speech to text not installed, no Internet access: the 0.21 transcription checks are skipped)"
else
  check "model in use cannot be removed" "$(c DELETE "/api/stt/models/$(c GET /api/stt | py 'print(d["model"])')" -o /dev/null -w 'code %{http_code}')" "code 409"
  vm 'sudo DEBIAN_FRONTEND=noninteractive apt-get install -y -qq espeak-ng >/dev/null 2>&1; sudo mkdir -p /srv/strata/main/Photos/e2e-0210/Voice && sudo espeak-ng -s 140 -w /tmp/e2e-0210.wav "Hello. The lighthouse keeper rang the bell at noon." && sudo ffmpeg -loglevel error -y -f lavfi -i testsrc=size=320x240:rate=10 -i /tmp/e2e-0210.wav -shortest -c:v libx264 -pix_fmt yuv420p -c:a aac /srv/strata/main/Photos/e2e-0210/clip.mp4'
  check "settings saved (English, WebVTT)" "$(c PUT /api/stt/settings -d '{"language":"en","format":"vtt"}' -o /dev/null -w 'code %{http_code}')" "code 200"
  check "subtitles generated as WebVTT" "$(job "$(c POST /api/stt/subtitles -d '{"path":"/srv/strata/main/Photos/e2e-0210/clip.mp4"}')")" "success"
  check "a .vtt file next to the video" "$(vm 'sudo head -1 /srv/strata/main/Photos/e2e-0210/clip.en.vtt')" "WEBVTT"
  check "no second .srt track" "$(vm 'test -e /srv/strata/main/Photos/e2e-0210/clip.en.srt && echo there || echo none')" "none"
  TR=$(c GET '/api/stt/transcript?path=/srv/strata/main/Photos/e2e-0210/clip.mp4')
  check "transcript with timed lines" "$(echo "$TR" | py 'print(len(d["cues"]) > 0, d["source"])')" "True clip.en.vtt"
  check "transcript: the words spoken" "$(echo "$TR" | py 'print(d["text"])' | heard)" "heard"
  check "timed lines: the same words" "$(echo "$TR" | py 'print(" ".join(c["text"] for c in d["cues"]))' | heard)" "heard"
  # alice is in @famille, which may open Photos: an account without shares.
  c POST /api/users -d '{"username":"sttnobody","password":"Stt-Nobody-Pass-1","role":"user","groups":[]}' >/dev/null
  SJ=$(mktemp)
  curl -s -c "$SJ" -H 'X-Strata: 1' -H 'Content-Type: application/json' -X POST "$B/api/login" -d '{"username":"sttnobody","password":"Stt-Nobody-Pass-1"}' >/dev/null
  check "member outside her shares gets no transcript" "$(curl -s -b "$SJ" -H 'X-Strata: 1' "$B/api/stt/transcript?path=/srv/strata/main/Photos/e2e-0210/clip.mp4" -o /dev/null -w 'code %{http_code}')" "code 40"
  check "alice, who may open Photos, gets it" "$(u GET '/api/stt/transcript?path=/srv/strata/main/Photos/e2e-0210/clip.mp4' -o /dev/null -w 'code %{http_code}')" "code 200"
  rm -f "$SJ"; c DELETE /api/users/sttnobody >/dev/null
  # The background work transcribes a voice note of a chosen folder by itself.
  vm 'sudo ffmpeg -loglevel error -y -i /tmp/e2e-0210.wav /srv/strata/main/Photos/e2e-0210/Voice/memo.m4a'
  check "voice-note folder saved" "$(c PUT /api/stt/settings -d '{"language":"en","format":"vtt","voiceFolders":["/srv/strata/main/Photos/e2e-0210/Voice"],"limits":{"threads":1}}' -o /dev/null -w 'code %{http_code}')" "code 200"
  c POST /api/stt/background/scan >/dev/null
  for _ in $(seq 1 90); do vm 'sudo test -s /srv/strata/main/Photos/e2e-0210/Voice/memo.transcript.txt' && break; sleep 4; done
  check "voice note transcribed in the background" "$(vm 'sudo cat /srv/strata/main/Photos/e2e-0210/Voice/memo.transcript.txt' | heard)" "heard"
  check "background state reported" "$(c GET /api/stt | py 'b = d["background"]; print(b["error"] == "", b["paused"] in ("", "busy", "hours", "battery", "shutdown"))')" "True True"
  check "settings in the configuration backup" "$(c POST /api/config/export -d '{}' | py 'print(d["config"]["speech"]["voiceFolders"])')" "e2e-0210/Voice"
  c PUT /api/stt/settings -d '{}' >/dev/null
  c POST /api/files/delete -d '{"paths":["/srv/strata/main/Photos/e2e-0210"]}' >/dev/null
fi
