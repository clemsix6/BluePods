#!/usr/bin/env bash
# What ssh does with a tunnel when another program already holds one of the two local addresses.
set -uo pipefail

work=$(mktemp -d)
ssh -V

ssh-keygen -q -t ed25519 -N '' -f "$work/host"
ssh-keygen -q -t ed25519 -N '' -f "$work/user"
cp "$work/user.pub" "$work/authorized"
cat > "$work/sshd_config" <<CONFIG
Port 2222
ListenAddress 127.0.0.1
HostKey $work/host
AuthorizedKeysFile $work/authorized
StrictModes no
UsePAM no
PidFile $work/sshd.pid
CONFIG
/usr/sbin/sshd -D -e -f "$work/sshd_config" 2> "$work/sshd.log" &
sleep 1

login=(-p 2222 -i "$work/user" -o StrictHostKeyChecking=no -o "UserKnownHostsFile=$work/known" -o BatchMode=yes -N)
short=(-L 9100:localhost:9200)
long=(-o ExitOnForwardFailure=yes -L 127.0.0.1:9100:localhost:9200 -L '[::1]:9100:localhost:9200')

# hold <address>: another program takes the port on one address.
hold() {
  python3 - "$1" <<'PYTHON' &
import socket, sys, time
family = socket.AF_INET6 if ":" in sys.argv[1] else socket.AF_INET
taken = socket.socket(family)
taken.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
taken.bind((sys.argv[1], 9100))
taken.listen()
time.sleep(8)
PYTHON
  holder=$!
  sleep 1
}

# attempt <what> <arguments>: says whether ssh stays, and on which addresses it listens.
attempt() {
  local what=$1
  shift
  ssh "${login[@]}" "$@" "$USER@127.0.0.1" 2> "$work/said" &
  local client=$!
  sleep 3
  if kill -0 "$client" 2>/dev/null; then
    echo "$what: ssh STAYS, listening on $(ss -ltnpH 'sport = :9100' | grep "pid=$client," | awk '{print $4}' | tr '\n' ' ')"
    kill "$client"
  else
    echo "$what: ssh STOPS"
  fi
  wait "$client" 2>/dev/null
  sed 's/^/    ssh said: /' "$work/said" | grep -v "Permanently added"
}

attempt "short command, nothing taken" "${short[@]}"
attempt "long command, nothing taken" "${long[@]}"
for address in ::1 127.0.0.1; do
  hold "$address"
  attempt "short command, $address taken" "${short[@]}"
  attempt "long command, $address taken" "${long[@]}"
  wait "$holder"
done
tail -3 "$work/sshd.log"
