#!/bin/sh
# Use only the published image, and leave the running service alone on error.
set -eu
image=ghcr.io/openpak/minecraft:latest
name=openpak-minecraft-core
ref=$(podman inspect --format '{{.ImageName}}' "$name")
[ "$ref" = "$image" ] || { echo "unexpected Minecraft image, skipping"; exit 0; }
podman pull --quiet "$image" >/dev/null
want=$(podman image inspect --format '{{.Id}}' "$image")
have=$(podman inspect --format '{{.Image}}' "$name")
[ -n "$want" ] && [ -n "$have" ] || exit 1
[ "$want" != "$have" ] || exit 0

# Check the candidate before reserving an idle window. Never start a second
# game server or mount the live world for this check.
podman run --rm --network=none "$image" version >/dev/null
state=$(podman exec "$name" /minecraft drain)
case "$state" in
    busy) echo "Minecraft relay busy, deferring update"; exit 0 ;;
    idle) systemctl --user restart "$name.service" ;;
    *) echo "unexpected Minecraft drain response" >&2; exit 1 ;;
esac
[ "$(podman inspect --format '{{.Image}}' "$name")" = "$want" ] || exit 1
for n in 1 2 3 4 5 6 7 8 9 10 11 12; do
    if podman exec "$name" /minecraft healthcheck >/dev/null 2>&1; then
        echo "Minecraft relay updated and healthy"
        exit 0
    fi
    sleep 5
done
echo "Minecraft health check failed" >&2
exit 1
