#!/bin/bash
# Install, update, check or remove agent-hub on a Linux machine over SSH, as
# a systemd user service. It is built here (agent-hub is pure Go, and the web
# app is built with this Mac's Node), so the other machine needs neither.
#
#   deploy/remote/install.sh HOST install     build, copy, back up configs once, start
#   deploy/remote/install.sh HOST update      build, copy, restart (same as install)
#   deploy/remote/install.sh HOST status      service state, health and version
#   deploy/remote/install.sh HOST logs        the last 60 log lines
#   deploy/remote/install.sh HOST uninstall   stop and remove the service and program;
#                                             keeps the database and config backups
#
# On HOST: program in ~/agent-hub, database in ~/.local/share/agent-hub,
# log in ~/.local/state/agent-hub.log, unit ~/.config/systemd/user/agent-hub.service.
# It serves 127.0.0.1:7788 on HOST only; reach it with an SSH tunnel:
#   ssh -N -L 7788:127.0.0.1:7788 HOST    then open http://127.0.0.1:7788 (agent-hub answers
#   only on its own port; if this Mac runs agent-hub too, use -L "[::1]:7788:127.0.0.1:7788"
#   and open http://[::1]:7788)
set -euo pipefail

HOST="${1:?usage: $0 HOST install|update|status|logs|uninstall}"
CMD="${2:-status}"
REPO="$(cd "$(dirname "$0")/../.." && pwd)"
UNIT=agent-hub.service

remote() { ssh -o BatchMode=yes "$HOST" "$@"; }

status() {
	remote 'systemctl --user is-active agent-hub.service; curl -s -m 3 http://127.0.0.1:7788/healthz; echo; curl -s -m 3 http://127.0.0.1:7788/api/version; echo'
}

case "$CMD" in
install | update)
	case "$(remote uname -m)" in
	x86_64) ARCH=amd64 ;;
	aarch64 | arm64) ARCH=arm64 ;;
	*) echo "unsupported architecture" >&2; exit 1 ;;
	esac
	OUT="$REPO/bin/agent-hub-linux-$ARCH"
	(cd "$REPO" && GOOS=linux GOARCH=$ARCH CGO_ENABLED=0 go build -o "$OUT" ./cmd/agent-hub)
	(
		cd "$REPO/web"
		[ -d node_modules ] || npm ci --no-audit --no-fund
		npm run build --silent
	)
	# The program goes in beside the running one and replaces it in one rename.
	remote 'mkdir -p ~/agent-hub/bin ~/agent-hub/web.new ~/.local/state ~/.config/systemd/user'
	scp -q "$OUT" "$HOST:agent-hub/bin/agent-hub.new"
	COPYFILE_DISABLE=1 tar --no-xattrs -C "$REPO/web/dist" -czf - . | remote 'tar -C ~/agent-hub/web.new -xzf -'
	remote 'chmod 755 ~/agent-hub/bin/agent-hub.new && mv ~/agent-hub/bin/agent-hub.new ~/agent-hub/bin/agent-hub &&
		rm -rf ~/agent-hub/web.old && { [ ! -d ~/agent-hub/web ] || mv ~/agent-hub/web ~/agent-hub/web.old; } &&
		mkdir -p ~/agent-hub/web && mv ~/agent-hub/web.new ~/agent-hub/web/dist && rm -rf ~/agent-hub/web.old'
	# agent-hub connects Claude Code and Codex on its first start, editing their
	# configs. Keep the originals once, before it ever runs here.
	remote 'b=~/agent-hub/config-backup; if [ ! -d "$b" ]; then mkdir -p "$b"; chmod 700 "$b";
		for f in ~/.claude.json ~/.claude/settings.json ~/.codex/config.toml ~/.codex/hooks.json; do
			[ -f "$f" ] && cp -p "$f" "$b/$(echo "${f#$HOME/}" | tr / _)"; done; echo "configs backed up to $b"; fi'
	remote 'cat > ~/.config/systemd/user/agent-hub.service' <<'EOF'
[Unit]
Description=agent-hub
After=network.target

[Service]
WorkingDirectory=%h/agent-hub
ExecStart=%h/agent-hub/bin/agent-hub serve -addr 127.0.0.1:7788
Environment=PATH=%h/.local/bin:/usr/local/bin:/usr/bin:/bin
Restart=always
RestartSec=3
StandardOutput=append:%h/.local/state/agent-hub.log
StandardError=append:%h/.local/state/agent-hub.log

[Install]
WantedBy=default.target
EOF
	remote "systemctl --user daemon-reload && systemctl --user enable -q $UNIT && systemctl --user restart $UNIT"
	for _ in $(seq 1 20); do
		if remote 'curl -sf -m 2 http://127.0.0.1:7788/healthz >/dev/null'; then
			status
			exit 0
		fi
		sleep 1
	done
	echo "agent-hub did not become healthy; recent log:" >&2
	remote 'tail -30 ~/.local/state/agent-hub.log' >&2
	exit 1
	;;
status) status ;;
logs) remote 'tail -60 ~/.local/state/agent-hub.log' ;;
uninstall)
	remote "systemctl --user disable -q --now $UNIT 2>/dev/null; rm -f ~/.config/systemd/user/$UNIT; systemctl --user daemon-reload;
		rm -rf ~/agent-hub/bin ~/agent-hub/web"
	echo "Removed the service and program. Kept on $HOST:"
	echo "  database      ~/.local/share/agent-hub"
	echo "  config backup ~/agent-hub/config-backup (restore these to undo agent-hub's Claude Code/Codex connection)"
	;;
*) echo "unknown command $CMD" >&2; exit 1 ;;
esac
