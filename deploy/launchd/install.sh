#!/bin/bash
# Build agent-hub and (re)install it as a per-user launchd service.
# The service starts at login and is restarted if it exits.
set -euo pipefail

LABEL=local.agent-hub
REPO="$(cd "$(dirname "$0")/../.." && pwd)"
BIN="$REPO/bin/agent-hub"
PLIST="$HOME/Library/LaunchAgents/$LABEL.plist"
LOG="$HOME/Library/Logs/agent-hub.log"
DOMAIN="gui/$(id -u)"

# A fixed PATH for stdio MCP servers (npx, uvx, ...). Built from known places
# rather than copied from this shell, which may hold session-only entries.
SVC_PATH="$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin"
# fnm's default alias follows the default Node version; its per-shell dirs are temporary.
FNM_DEFAULT="${FNM_DIR:-$HOME/.local/share/fnm}/aliases/default/bin"
[ -d "$FNM_DEFAULT" ] && SVC_PATH="$SVC_PATH:$FNM_DEFAULT"
SVC_PATH="$SVC_PATH:/usr/bin:/bin:/usr/sbin:/sbin"

# AGENT_HUB_ADDR=0.0.0.0:7788 lets other machines in, with the key from
# `agent-hub key`. Unset, agent-hub serves this Mac only.
ADDR="${AGENT_HUB_ADDR:-}"
EXTRA_ARGS=""
if [ -n "$ADDR" ]; then
	# Checked here, before the running service is stopped: serve refuses
	# anything else, which would leave no service at all.
	case "$ADDR" in
	127.0.0.1:7788 | localhost:7788 | 0.0.0.0:7788 | :7788 | "[::]:7788") ;;
	*) echo "AGENT_HUB_ADDR must be 0.0.0.0:7788 (every address) or 127.0.0.1:7788 (this Mac only)" >&2; exit 1 ;;
	esac
	EXTRA_ARGS="<string>serve</string><string>-addr</string><string>$ADDR</string>"
fi

cd "$REPO"
go build -o "$BIN" ./cmd/agent-hub
# The web interface the service serves at http://127.0.0.1:7788/.
(
	cd web
	[ -d node_modules ] || npm ci --no-audit --no-fund
	npm run build --silent
)

mkdir -p "$HOME/Library/LaunchAgents" "$HOME/Library/Logs"
cat > "$PLIST" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>$LABEL</string>
	<key>ProgramArguments</key>
	<array>
		<string>$BIN</string>$EXTRA_ARGS
	</array>
	<key>WorkingDirectory</key><string>$REPO</string>
	<key>EnvironmentVariables</key>
	<dict>
		<!-- launchd's default PATH has no npx/uvx; stdio MCP servers need them. -->
		<key>PATH</key><string>$SVC_PATH</string>
	</dict>
	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key><true/>
	<key>ThrottleInterval</key><integer>10</integer>
	<key>ProcessType</key><string>Background</string>
	<key>StandardOutPath</key><string>$LOG</string>
	<key>StandardErrorPath</key><string>$LOG</string>
</dict>
</plist>
EOF

# Replace any running copy, then start the new one.
launchctl bootout "$DOMAIN/$LABEL" 2>/dev/null || true
# bootout returns before the unload finishes; bootstrap fails until it has.
for _ in $(seq 1 50); do
	launchctl print "$DOMAIN/$LABEL" >/dev/null 2>&1 || break
	sleep 0.2
done
launchctl bootstrap "$DOMAIN" "$PLIST"

for _ in 1 2 3 4 5; do
	if curl -fs http://127.0.0.1:7788/healthz >/dev/null; then
		echo "agent-hub running ($DOMAIN/$LABEL), log: $LOG"
		exit 0
	fi
	sleep 1
done
echo "agent-hub did not come up; see $LOG" >&2
exit 1
