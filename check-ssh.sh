#!/usr/bin/env bash
# One-shot cssh launcher. Authentication only, no shell or session channel.
set -euo pipefail
if (( $# != 1 )) || [[ -z $1 || $1 == -* || $1 == *[[:space:]]* ]]; then
    echo "Usage: ./cssh --launcher ./check-ssh.sh connect HOST (one host only)" >&2
    exit 2
fi
target=$1
umask 077
# Keep the private control socket under the caller's working directory.
work=$(mktemp -d ./.cssh-check.XXXXXXXX)
socket="$work/ctl"
pid=
cleanup() {
    if [[ -n $pid ]]; then
        kill "$pid" 2>/dev/null || true
        wait "$pid" 2>/dev/null || true
    fi
    [[ ! -S $socket ]] || unlink "$socket"
    rmdir "$work"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

# Ignore configured commands, jump hosts and forwarding. Keep normal key
# verification and never add a host key, prompt for a secret or reuse a session.
options=(-F none -n -T -N -S "$socket"
    -o BatchMode=yes -o StrictHostKeyChecking=yes -o UpdateHostKeys=no
    -o PreferredAuthentications=publickey -o ClearAllForwardings=yes
    -o ConnectTimeout=5 -o ConnectionAttempts=1)
if [[ -n ${CSSH_CHECK_KNOWN_HOSTS:-} ]]; then
    options+=(-o "UserKnownHostsFile=\"$CSSH_CHECK_KNOWN_HOSTS\"" -o GlobalKnownHostsFile=none)
fi
if [[ -n ${CSSH_CHECK_KEY:-} ]]; then
    options+=(-i "$CSSH_CHECK_KEY" -o IdentitiesOnly=yes -o IdentityAgent=none)
fi

# OpenSSH creates its private master socket after successful authentication.
# Stop the foreground child even if the check is interrupted or times out.
ssh "${options[@]}" -M "$target" &
pid=$!
until [[ -S $socket ]]; do
    if ! kill -0 "$pid" 2>/dev/null; then
        wait "$pid" || true
        pid=
        echo "SSH authentication did not complete for $target" >&2
        exit 1
    fi
    if (( SECONDS >= 10 )); then
        echo "SSH check timed out for $target" >&2
        exit 1
    fi
    sleep 0.02
done
# -O exit is a local control message to our own SSH client.
ssh "${options[@]}" -q -O exit "$target"
# A sessionless (-N) master can return 255 because there is no remote exit
# status. Accept it only after the control client confirmed shutdown above.
status=0
wait "$pid" || status=$?
pid=
if (( status != 0 && status != 255 )); then exit "$status"; fi
printf 'Authenticated and disconnected from %s\n' "$target"
