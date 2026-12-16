#!/usr/bin/env bash
# Rebuild the README animation from a disposable inventory and a private tmux.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
root=$PWD
source ./go-env.sh
export GOPROXY=off
DEMO_TMUX=$(command -v tmux)
export DEMO_TMUX
work=$(mktemp -d "$build/demo.XXXXXXXX")
export DEMO_SOCKET="$work/tmux.sock"
server() { "$DEMO_TMUX" -f /dev/null -S "$DEMO_SOCKET" "$@"; }
cleanup() {
    server kill-server 2>/dev/null || true
    cd "$root"
    rm -r -- "$work"
}
trap cleanup EXIT
go build -mod=readonly -buildvcs=false -o "$work/cssh" .
go build -o "$work/render" ./demo/render.go
cd "$work"
unset TMUX TMUX_PANE
export HOME="$work" TMUX_TMPDIR="$work" SHELL=/bin/sh CSSH_DB=demo.db CSSH_RUNNER=builtin
mkdir bin
cat > bin/tmux <<'SH'
#!/bin/sh
# Keep the panes detached for capture.
if [ "$1" = attach-session ]; then exit 0; fi
exec "$DEMO_TMUX" -f /dev/null -S "$DEMO_SOCKET" "$@"
SH
cp "$root/demo/host.sh" bin/ssh
chmod +x bin/{tmux,ssh}
# No system SSH client is available to the application.
demo_cssh() { PATH="$work/bin" "$work/cssh" "$@"; }

demo_cssh group add prod -s p --description 'Production servers' >/dev/null
demo_cssh group add stage -s s --description 'Staging servers' >/dev/null
demo_cssh group add data -s d --description 'Database servers' --exclude-from-all >/dev/null
for name in web01 web02 web03 web04 db01 db02; do
    case $name in
        web0[12]) group=prod ;;
        web0[34]) group=stage ;;
        db*) group=data ;;
    esac
    case $name in
        *[13]) location="North Office" ;;
        *) location="South Office" ;;
    esac
    demo_cssh host add "$name" --groups "$group" --location "$location" --username ops >/dev/null
done
demo_cssh --help > help
demo_cssh -l > list

# Wait for a complete prompt instead of relying on the speed of the machine.
capture() {
    local target=$1 expected=$2 text attempt
    for ((attempt=0; attempt<150; attempt++)); do
        text=$(server capture-pane -pt "$target")
        if [[ $text == *"$expected" && $text == *"${3:-}"* ]]; then
            printf '%s\n' "$text"
            return
        fi
        sleep 0.02
    done
    printf 'Missing prompt %s in %s\n%s\n' "$expected" "$target" "$text" >&2
    exit 1
}

PATH="$work/bin" server new-session -d -s manager -x 110 -y 56 "$work/cssh" manage
capture manager: 'Choose >' > menu
server send-keys -t manager: 2 Enter
capture manager: 'back >' >/dev/null
server send-keys -t manager: a Enter
capture manager: 'Group name [] >' >/dev/null
reply() {
    server send-keys -t manager: "$1" Enter
    capture manager: "$2" >/dev/null
}
reply web 'digit [] >'
reply w 'separated [] >'
reply '' 'Description [] >'
reply 'Web servers' '[false] >'
reply '' '[y/N] >'
reply y 'Choose >'
capture manager: 'Choose >' 'Saved.' > saved
server send-keys -t manager: q Enter

demo_cssh group include web web01 web02 web03 web04 > membership-result
demo_cssh --help > updated
demo_cssh --dry-run --web > targets
demo_cssh --web
server resize-window -t cssh-0: -x 110 -y 30
server select-layout -t cssh-0: tiled
server list-panes -t cssh-0: -F '#{pane_id} #{pane-border-format} #{synchronize-panes}' > panes
[[ $(wc -l < panes) == 4 ]]
while read -r pane name sync; do
    [[ $name =~ ^web0[1-4]$ && $sync == 1 ]]
    capture "$pane" "ops@$name:~$" >/dev/null
done < panes
# A single keystroke stream must reach all four mock shells via tmux.
read -r first _ < panes
for cmd in hostname 'uptime -p' 'df -h /'; do
    server send-keys -t "$first" "$cmd" Enter
    while read -r pane name sync; do
        capture "$pane" "ops@$name:~$" "$cmd" > "$name"
    done < panes
done

./render
mv demo.gif "$root/demo/cssh.gif"
