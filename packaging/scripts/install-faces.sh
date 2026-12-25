#!/bin/bash
# Installs the face recognition of the surveillance cameras (opt-in, turned
# on per camera in Surveillance): two small models, downloaded once and
# pinned by SHA-256 (the same files as the smart photos, copied from there
# when they are already on the NAS):
#   - YuNet face detector (OpenCV Zoo, MIT, 0.2 MB)
#   - SFace face embeddings (OpenCV Zoo, Apache 2.0, 37 MB)
# They run on the processor of the NAS, sandboxed, only on the people the
# person and vehicle detection found: no picture or face ever leaves the
# NAS. Needs the person and vehicle detection (component "detect").
set -euo pipefail
# apt-get waits for another package manager instead of failing.
. "$(dirname "$0")/apt-wait"
export DEBIAN_FRONTEND=noninteractive
if ! dpkg -s python3-onnxruntime python3-numpy python3-pil >/dev/null 2>&1; then
  apt-get update
  apt-get install -y --no-install-recommends python3-onnxruntime python3-numpy python3-pil curl ca-certificates
fi

DIR=/usr/local/lib/strata/detect/faces
PHOTOML=/usr/local/lib/strata/photoml/models
install -d -m 755 /usr/local/lib/strata/detect "$DIR"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
fetch() { # url name sha256
  if [ -f "$DIR/$2" ] && echo "$3  $DIR/$2" | sha256sum -c --quiet 2>/dev/null; then
    echo ">> $2 already there"
    return
  fi
  if [ -f "$PHOTOML/$2" ] && echo "$3  $PHOTOML/$2" | sha256sum -c --quiet 2>/dev/null; then
    echo ">> $2 copied from the smart photos"
    install -m 644 "$PHOTOML/$2" "$DIR/$2"
    return
  fi
  echo ">> downloading $2"
  curl -fsSL --proto '=https' --tlsv1.2 --retry 3 -o "$tmp/$2" "$1"
  echo "$3  $tmp/$2" | sha256sum -c --quiet || { echo "checksum mismatch for $2: download refused" >&2; exit 1; }
  install -m 644 "$tmp/$2" "$DIR/$2"
}
HF=https://huggingface.co
fetch $HF/opencv/face_detection_yunet/resolve/3cc26e7f1014a5ee5d74a42acee58bafc9d0a310/face_detection_yunet_2023mar.onnx face_detection_yunet_2023mar.onnx 8f2383e4dd3cfbb4553ea8718107fc0423210dc964f9f4280604804ed2552fa4
fetch $HF/opencv/face_recognition_sface/resolve/3d7082438a6e4551e840c9b2bb60b71e8da4b524/face_recognition_sface_2021dec.onnx face_recognition_sface_2021dec.onnx 0ba9fbfa01b5270c96627c4ef784da859931e02f04419c829e83484087c34e79
fetch $HF/opencv/face_detection_yunet/resolve/3cc26e7f1014a5ee5d74a42acee58bafc9d0a310/LICENSE LICENSE-yunet c83b8120c50ccbd4c4f96edf53141bdd566ebb8f8e9227e415326aa1b1aba958
fetch $HF/opencv/face_recognition_sface/resolve/3d7082438a6e4551e840c9b2bb60b71e8da4b524/LICENSE LICENSE-sface cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30
echo ">> Face recognition is installed: turn it on in Surveillance → Settings, then camera by camera"
