# shellcheck shell=bash
# Sourced by vm/e2e-test.sh and vm/e2e-section.sh (uses their vm).
# pull_image <image>…: downloads images in the VM before a section installs
# the app that uses them, so that a busy registry on a CI runner (Docker
# Hub's anonymous rate limit, a timeout, a dropped connection) costs a wait
# instead of the section and everything after it. Four rounds over about
# 1 min 40 s; each round tries the image, then the same image from another
# registry, tagged under the expected name: Google's public Docker Hub mirror
# (mirror.gcr.io, no account) for Docker Hub images, ghcr.io and the mirror
# for lscr.io/linuxserver. Prints why when an image could not be had, and
# returns 1 then (the install that follows says the rest).
image_sources() { # image_sources <image>: the image, then other places with the same image
  local img=$1 path
  echo "$img"
  case "$img" in
    lscr.io/linuxserver/*) path=${img#lscr.io/}; echo "ghcr.io/$path"; echo "mirror.gcr.io/$path" ;;
    docker.io/*) path=${img#docker.io/}; [[ $path == */* ]] || path=library/$path; echo "mirror.gcr.io/$path" ;;
    *.*/* | localhost*) ;; # another registry: itself only
    */*) echo "mirror.gcr.io/$img" ;;
    *) echo "mirror.gcr.io/library/$img" ;;
  esac
}
pull_image() {
  local img src out rc=0
  for img in "$@"; do
    local got=""
    for w in 0 10 30 60; do
      sleep "$w"
      for src in $(image_sources "$img"); do
        if out=$(vm "sudo docker pull -q '$src' 2>&1 && if [ '$src' != '$img' ]; then sudo docker tag '$src' '$img'; fi" 2>&1); then
          got=$src
          break 2
        fi
      done
    done
    if [ -z "$got" ]; then
      printf '    \033[33mimage %s not downloaded (4 rounds, %s): %s\033[0m\n' "$img" "$(image_sources "$img" | tr '\n' ' ')" "$(echo "$out" | tail -2 | tr '\n' ' ' | cut -c1-300)"
      rc=1
    elif [ "$got" != "$img" ]; then
      printf '    image %s taken from %s\n' "$img" "$got"
    fi
  done
  return $rc
}
