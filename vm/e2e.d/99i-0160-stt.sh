# shellcheck shell=bash
# 0.16: speech to text installed from the interface (whisper.cpp pinned by
# its SHA-256, the fast model), a short spoken clip transcribed and found by
# the full-text search, subtitles generated for a video as a task, and an
# existing subtitle file never replaced. Skipped without Internet access
# (the program and the model are downloaded).

section "Speech to text"
check "state before install" "$(c GET /api/stt | py 'print(d["installed"], [m["id"] for m in d["models"]][:2], d["model"] in ("", "custom"))')" "False ['fast', 'better'] True"
check "subtitles refused while not installed" "$(c POST /api/stt/subtitles -d '{"path":"/srv/strata/main/Media/none.mkv"}')" "not installed"
if ! vm 'curl -sfI -m 20 https://huggingface.co/ >/dev/null && curl -sfI -m 20 https://github.com/ >/dev/null && echo up' | grep -q up; then
  echo "  (no Internet access from the VM: speech-to-text checks skipped)"
else
  check "speech to text installed (fast model, checked)" "$(job "$(c POST /api/stt/install -d '{"model":"fast"}')")" "success"
  check "installed with the fast model" "$(c GET /api/stt | py 'print(d["installed"], d["model"], d["binary"], d["ffmpeg"])')" "True fast True True"
  check "whisper.cpp pinned release" "$(vm 'cat /usr/local/lib/strata/whisper/.release')" "b5907"
  check "model matches its SHA-256" "$(vm 'sudo sha256sum /usr/local/lib/strata/whisper-models/ggml-base-q5_1.bin')" "422f1ae452ade6f30a004d7e5c6a43195e4433bc370bf23fac9cc591f01a8898"
  # whisper.cpp runs as the sandbox account: it must read the model (0.18.6
  # kept it under the 0700 /var/lib/strata and every transcription failed).
  # Checked as nobody: the sandbox account is only created at its first use,
  # which depends on the sections run before this one.
  check "model readable by an unprivileged account" "$(vm 'sudo -u nobody head -c 4 /usr/local/lib/strata/whisper-models/ggml-base-q5_1.bin | wc -c')" "4"
  check "component listed as installed" "$(c GET /api/system/components | py 'print(d.get("stt"))')" "True"
  # A spoken clip (espeak-ng) and a video carrying it.
  vm 'sudo DEBIAN_FRONTEND=noninteractive apt-get install -y -qq espeak-ng >/dev/null 2>&1; sudo mkdir -p /srv/strata/main/Photos/e2e-stt && sudo espeak-ng -s 140 -w /tmp/e2e-voice.wav "Hello. This is a recording about the lighthouse and the harbour. The lighthouse is white." && sudo ffmpeg -loglevel error -y -i /tmp/e2e-voice.wav /srv/strata/main/Photos/e2e-stt/voice-note.m4a && sudo ffmpeg -loglevel error -y -f lavfi -i testsrc=size=320x240:rate=10 -i /tmp/e2e-voice.wav -shortest -c:v libx264 -pix_fmt yuv420p -c:a aac /srv/strata/main/Photos/e2e-stt/talk.mp4'
  check "voice note transcribed" "$(c POST /api/files/transcribe -d '{"path":"/srv/strata/main/Photos/e2e-stt/voice-note.m4a"}' | py 'print(d["text"].lower(), d.get("transcript"))')" "lighthouse"
  check "transcript next to the note" "$(vm 'sudo cat /srv/strata/main/Photos/e2e-stt/voice-note.transcript.txt' | tr 'A-Z' 'a-z')" "lighthouse"
  check "full-text index rebuilt" "$(job "$(c POST /api/files/fulltext/reindex)")" "success"
  check "search finds the voice note by a spoken word" "$(c GET '/api/files/fulltext?q=lighthouse' | py 'print([h["name"] for h in d["hits"]])')" "voice-note.m4a"
  check "subtitles generated as a task" "$(job "$(c POST /api/stt/subtitles -d '{"path":"/srv/strata/main/Photos/e2e-stt/talk.mp4"}')")" "success"
  check "subtitles in the spoken language" "$(vm 'sudo cat /srv/strata/main/Photos/e2e-stt/talk.en.srt' | tr 'A-Z' 'a-z')" "-->"
  check "player lists the generated track" "$(c GET '/api/files/probe?path=/srv/strata/main/Photos/e2e-stt/talk.mp4' | py 'print([s.get("lang") for s in d.get("subtitles") or []])')" "'en'"
  vm "echo 'my own subtitles' | sudo tee /srv/strata/main/Photos/e2e-stt/talk.en.srt >/dev/null"
  check "second run succeeds" "$(job "$(c POST /api/stt/subtitles -d '{"path":"/srv/strata/main/Photos/e2e-stt/talk.mp4"}')")" "success"
  check "an existing .srt is never replaced" "$(vm 'sudo cat /srv/strata/main/Photos/e2e-stt/talk.en.srt')" "my own subtitles"
  check "member outside her shares refused" "$(u POST /api/stt/subtitles -d '{"path":"/srv/strata/fast/e2e-none.mp4"}' -o /dev/null -w 'code %{http_code}')" "code 40"
  # An install from 0.16-0.18.6 (model in /var/lib/strata/stt) is moved to
  # the readable folder at start, its checksum checked again.
  # (Globs under /var/lib/strata, 0700, are expanded by a root shell.)
  vm 'sudo sh -c "mkdir -p /var/lib/strata/stt && mv /usr/local/lib/strata/whisper-models/* /var/lib/strata/stt/ && chmod 600 /var/lib/strata/stt/*" && sudo systemctl restart strata'; sleep 3; wait_api
  for _ in $(seq 1 30); do vm 'test -f /usr/local/lib/strata/whisper-models/ggml-base-q5_1.bin' && break; sleep 1; done
  sleep 2 # the checksum is checked again before the mode is set
  check "old model folder migrated" "$(vm 'stat -c %a /usr/local/lib/strata/whisper-models/ggml-base-q5_1.bin; sudo test -e /var/lib/strata/stt || echo gone')" "644
gone"
  check "still installed after the move" "$(c GET /api/stt | py 'print(d["installed"], d["model"])')" "True fast"
  check "transcription after the move" "$(c POST /api/files/transcribe -d '{"path":"/srv/strata/main/Photos/e2e-stt/voice-note.m4a"}' | py 'print(d["text"].lower())')" "lighthouse"
  c POST /api/files/delete -d '{"paths":["/srv/strata/main/Photos/e2e-stt"]}' >/dev/null
fi
