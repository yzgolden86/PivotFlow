#!/usr/bin/env bash
set -euo pipefail

mode=${1:?expected verify or load}
directory=${2:?expected image directory}
reference=${3-}
case "$mode" in
  verify) reference=$(cd "${reference:?expected verified binary directory}" && pwd) ;;
  load)
    if [[ ! "$reference" =~ ^[0-9a-f]{64}$ ]]; then
      echo 'Invalid release image digest' >&2
      exit 1
    fi
    ;;
  *) echo 'Expected verify or load' >&2; exit 1 ;;
esac

cd "$directory"
evidence=()
for arch in amd64 arm64; do
  archive="pivotflow-image-$arch.tar"
  identity="pivotflow-image-$arch.id"
  proof="image-assets-$arch.json"
  for file in "$archive" "$archive.sha256" "$identity" "$proof"; do
    if [[ ! -f "$file" || ! -s "$file" || -L "$file" ]]; then
      echo "Missing or invalid image artifact $file" >&2
      exit 1
    fi
  done
  actual=$(sha256sum -b "$archive")
  if [[ "${actual%% *}  $archive" != "$(<"$archive.sha256")" ]]; then
    echo "Image checksum mismatch for $arch" >&2
    exit 1
  fi
  if [[ ! "$(<"$identity")" =~ ^sha256:[0-9a-f]{64}$ ]]; then
    echo "Invalid image ID for $arch" >&2
    exit 1
  fi
  if [[ "$mode" == verify ]]; then
    native="$reference/pivotflow-linux-$arch.assets.json"
    if [[ ! -f "$native" || ! -s "$native" || -L "$native" ]]; then
      echo "Missing or invalid binary proof for $arch" >&2
      exit 1
    fi
    if ! cmp -s "$native" "$proof"; then
      echo "Image proof does not match the verified binary for $arch" >&2
      exit 1
    fi
  fi
  evidence+=("$archive.sha256" "$identity" "$proof")
done

digest=$(sha256sum -b "${evidence[@]}" | sha256sum -b | cut -d ' ' -f 1)
if [[ "$mode" == load && "$digest" != "$reference" ]]; then
  echo 'Downloaded images differ from the release verification' >&2
  exit 1
fi

for arch in amd64 arm64; do
  if ! docker load --input "pivotflow-image-$arch.tar" >&2; then
    echo "Failed to load image for $arch" >&2
    exit 1
  fi
done
for arch in amd64 arm64; do
  expected=$(<"pivotflow-image-$arch.id")
  if ! actual=$(docker image inspect --format '{{.Os}}/{{.Architecture}} {{.Id}}' "pivotflow-verified:$arch"); then
    echo "Failed to inspect image for $arch" >&2
    exit 1
  fi
  if [[ "$actual" != "linux/$arch $expected" ]]; then
    echo "Loaded image does not match verified linux/$arch image" >&2
    exit 1
  fi
done
printf '%s\n' "$digest"
