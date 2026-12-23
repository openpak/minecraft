#!/bin/sh
set -eu
cd "$(dirname "$0")"
dir=$(mktemp -d "${TMPDIR:?set TMPDIR to a scratch directory}/minecraft-drain.XXXXXX")
trap 'rm -rf "$dir"' EXIT
export PATH="$dir:$PATH" record="$dir/calls"
cat > "$dir/podman" <<'STUB'
#!/bin/sh
echo "$*" >>"$record"
case "$*" in
    *ImageName*) echo "${ref:-ghcr.io/openpak/minecraft:latest}" ;;
    "image inspect"*) echo new ;;
    "inspect"*) if grep -q '^restart$' "$record"; then echo new; else echo "${running:-old}"; fi ;;
    *' /minecraft drain') [ "$state" != unavailable ] || exit 1; echo "$state" ;;
    "pull"*) [ "$state" != offline ] ;;
    "run"*) [ "$state" != broken ] ;;
    *' /minecraft healthcheck') exit 0 ;;
    *) exit 2 ;;
esac
STUB
cat > "$dir/systemctl" <<'STUB'
#!/bin/sh
[ "$*" = "--user restart openpak-minecraft-core.service" ] || exit 2
echo restart >>"$record"
STUB
chmod +x "$dir/podman" "$dir/systemctl"
export state=idle
ref=other ./drain-update.sh
running=new ./drain-update.sh
! grep -q ' /minecraft drain' "$record" || exit 1
state=busy ./drain-update.sh
for failure in unavailable offline broken unexpected; do
    if state=$failure ./drain-update.sh; then exit 1; fi
done
[ "$(grep -c '^restart$' "$record" || true)" = 0 ]
./drain-update.sh
[ "$(grep -c '^restart$' "$record")" = 1 ]
grep -q ' /minecraft healthcheck' "$record"
