#!/bin/bash
# Installs the local person and vehicle detection of the surveillance:
# ONNX Runtime, NumPy and Pillow from Debian, and the model, downloaded once
# and pinned by SHA-256:
#   - YOLOX-S object detector (Megvii, OpenCV Zoo, Apache 2.0), 8-bit, 9 MB
# The model runs on the processor of the NAS, sandboxed, for each movement
# of a camera: no picture ever leaves the NAS, no face is recognized.
set -euo pipefail
# apt-get waits for another package manager instead of failing.
. "$(dirname "$0")/apt-wait"
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y --no-install-recommends python3-onnxruntime python3-numpy python3-pil curl ca-certificates

DIR=/usr/local/lib/strata/detect/models
install -d -m 755 /usr/local/lib/strata/detect "$DIR"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
fetch() { # url name sha256
  if [ -f "$DIR/$2" ] && echo "$3  $DIR/$2" | sha256sum -c --quiet 2>/dev/null; then
    echo ">> $2 already there"
    return
  fi
  echo ">> downloading $2"
  curl -fsSL --proto '=https' --tlsv1.2 --retry 3 -o "$tmp/$2" "$1"
  echo "$3  $tmp/$2" | sha256sum -c --quiet || { echo "checksum mismatch for $2: download refused" >&2; exit 1; }
  install -m 644 "$tmp/$2" "$DIR/$2"
}
YOLOX=https://huggingface.co/opencv/object_detection_yolox/resolve/78c368f74ce73ee28fc7a1be418a598c71b58b52
fetch $YOLOX/object_detection_yolox_2022nov_int8.onnx object_detection_yolox_2022nov_int8.onnx 01a3b0f400b30bc1e45230e991b2e499ab42622485a330021947333fbaf03935
fetch $YOLOX/LICENSE LICENSE-yolox 0ec3668d3274bcf29e8a29e9576d5a2cd96fc78d3c5bec4387355a796e5d9088
echo ">> Person and vehicle detection is installed: each movement of a camera is now checked on the NAS"
