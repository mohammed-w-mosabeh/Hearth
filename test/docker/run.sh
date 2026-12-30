#!/usr/bin/env bash
# usage: run.sh TEST-BINARY-FOLDER -- Fusha and the Launcher on a real Docker.
# The Docker it cleans is one of its own, in a throwaway privileged container
# with no network; the host's is not touched.
set -euo pipefail
bin=$(realpath "${1:?usage: run.sh TEST-BINARY-FOLDER}")
cd "$(dirname "$0")"
# docker:29.6-dind, pinned by digest (SECURITY S24).
image=docker@sha256:bfec1f5159c63a81ca6fdedbd81404d2c0e16378ed0feec3bb3fbf3998847659
docker run --rm --privileged --network none -v "$bin:/t:ro" -v "$PWD/inside.sh:/inside.sh:ro" --entrypoint sh "$image" /inside.sh
