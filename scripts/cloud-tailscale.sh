#!/bin/sh
# Connects cloud machines to a tailnet, so that ase needs no relay. Linux only, as root.
#
#   cloud-tailscale.sh install   in the setup script: installs Tailscale, and a hook that starts it with each session
#   cloud-tailscale.sh start     from that hook: logs in with TS_CLIENT_SECRET, as TS_TAG or tag:ase-cloud
#
# TS_CLIENT_SECRET is a Tailscale OAuth client that can only create auth keys for that tag. Agents can read it.

# Everything runs from main, called on the last line, so a download that is cut off runs nothing.
main() {
	set -eu
	programs=/usr/local/bin
	case ${1-} in
	install)
		# Joined with &&, a failure inside the first would not stop it.
		install_tailscale
		install_hook
		;;
	start) start >&2 ;;
	*) problem "use install or start" ;;
	esac
}

install_tailscale() {
	case $(uname -sm) in
	"Linux x86_64") machine=amd64 ;;
	"Linux aarch64") machine=arm64 ;;
	*) problem "$(uname -sm) is not supported" ;;
	esac
	packages=https://pkgs.tailscale.com/stable
	downloads=$(mktemp -d)
	trap 'rm -rf "$downloads"' EXIT
	archive=$(download "$packages/?mode=json" | python3 -c 'import json, sys; print(json.load(sys.stdin)["Tarballs"][sys.argv[1]])' "$machine")
	download "$packages/$archive" >"$downloads/archive"
	echo "$(download "$packages/$archive.sha256")  $downloads/archive" | sha256sum -c - >/dev/null
	tar -xzf "$downloads/archive" --strip-components=1 -C "$downloads"
	install -m 755 "$downloads/tailscale" "$downloads/tailscaled" "$programs/"
	echo "Installed ${archive%.tgz} in $programs"
}

install_hook() {
	[ "$0" -ef "$programs/ase-tailnet" ] || install -m 755 "$0" "$programs/ase-tailnet"
	python3 - "$HOME/.claude/settings.json" "$programs/ase-tailnet start" <<-'PYTHON'
		import json, os, sys
		path, command = sys.argv[1:]
		settings = {}
		if os.path.exists(path):
		    with open(path) as file:
		        settings = json.load(file)
		groups = settings.setdefault("hooks", {}).setdefault("SessionStart", [])
		if not any(hook.get("command") == command for group in groups for hook in group["hooks"]):
		    groups.append({"hooks": [{"type": "command", "command": command, "timeout": 60}]})
		    os.makedirs(os.path.dirname(path), exist_ok=True)
		    with open(path, "w") as file:
		        json.dump(settings, file, indent=2)
	PYTHON
}

start() {
	if [ -z "${TS_CLIENT_SECRET-}" ]; then
		problem "TS_CLIENT_SECRET is not set, so this machine is not on the tailnet"
	fi
	secret=$TS_CLIENT_SECRET
	unset TS_CLIENT_SECRET
	exec 9>/tmp/ase-tailnet.lock
	flock 9
	if tailscale status >/dev/null 2>&1; then
		return
	fi
	if ! pgrep -x tailscaled >/dev/null; then
		mkdir -p /var/run/tailscale
		# With its state in memory, the machine leaves the tailnet when it stops, and copies do not share an identity.
		setsid tailscaled --tun=tailscale0 --state=mem: --statedir=/var/run/tailscale --no-logs-no-support \
			</dev/null >/tmp/tailscaled.log 2>&1 9>&- &
	fi
	tag=${TS_TAG:-tag:ase-cloud}
	for _ in 1 2 3 4 5 6 7 8 9 10; do
		[ -S /var/run/tailscale/tailscaled.sock ] && break
		sleep 0.5
	done
	tailscale up --auth-key="$secret?ephemeral=true&preauthorized=true" --advertise-tags="$tag" \
		--hostname=ase-cloud --accept-dns=false --timeout=40s
}

download() {
	curl --proto '=https' --tlsv1.2 -fsSL --retry 2 --connect-timeout 20 --max-time 90 "$1"
}

problem() {
	echo "cloud-tailscale.sh: $*" >&2
	exit 1
}

main "$@"
