#!/bin/sh
# Installs ase and apl in a cloud environment, and sets up the agents there. As the environment's setup script:
#   curl -fsSL --retry 2 --max-time 20 https://github.com/ghmeier/agent-session/releases/latest/download/cloud.sh | sh || true
# A setup script that fails stops the session, so a problem is only reported.

# Everything runs from main, called on the last line, so a download that is cut off runs nothing.
main() {
	# Keep the secret away from downloads, installers and unrelated subprocesses.
	unset ase_credential
	ase_credential=${ASE_ENROLL-}
	unset ASE_JOIN ASE_ENROLL
	export GIT_TERMINAL_PROMPT=0
	# Claude Code does not keep the result of a setup script that takes more than about 5 minutes.
	seconds_for_each_tool=110
	programs=/usr/local/bin
	if [ ! -d "$programs" ] || [ ! -w "$programs" ]; then
		programs=$HOME/.local/bin
		case :$PATH: in
		*":$programs:"*) ;;
		*) problem "$programs is not on your PATH, so add it" ;;
		esac
	fi
	export PATH="$programs:$PATH"

	if mkdir -p "$programs" && downloads=$(mktemp -d); then
		trap 'rm -rf "$downloads"' EXIT
		set_up_ase </dev/null
		unset ase_credential
		set_up_apl </dev/null
	else
		problem "nothing was installed"
	fi
	exit 0
}

set_up_ase() {
	deadline=$(($(date +%s) + seconds_for_each_tool))
	if ! install_ase; then
		problem "installing ase failed"
	elif [ -n "$ase_credential" ] && ! ASE_ENROLL="$ase_credential" "$programs/ase" device bootstrap; then
		problem "cloud enrollment failed"
	elif ! limited "$programs/ase" setup --yes; then
		problem "ase setup --yes failed"
	fi
}

set_up_apl() {
	deadline=$(($(date +%s) + seconds_for_each_tool))
	if ! install_apl; then
		problem "installing apl failed"
	elif [ "$(limited "$programs/apl" setup --help 2>/dev/null | sed -n '1s/^\(Usage: apl setup\).*/\1/p')" != "Usage: apl setup" ]; then
		problem "this version of apl has no setup command, so its plugin was not installed"
	elif ! limited "$programs/apl" setup --yes; then
		problem "apl setup --yes failed"
	fi
}

install_ase() {
	repository=https://github.com/ghmeier/agent-session
	case $(uname -s) in
	Linux) system=linux ;;
	Darwin) system=darwin ;;
	*) problem "there is no ase for $(uname -s)" && return 1 ;;
	esac
	case $(uname -m) in
	x86_64 | amd64) machine=amd64 ;;
	aarch64 | arm64) machine=arm64 ;;
	*) problem "there is no ase for $(uname -m)" && return 1 ;;
	esac

	download "$repository/releases/latest/download/checksums.txt" "$downloads/checksums.txt" || return 1
	line=$(grep "  agent-session_[^ ]*_${system}_$machine\.tar\.gz\$" "$downloads/checksums.txt") || return 1
	archive=${line##* }
	version=${archive#agent-session_}
	version=${version%"_${system}_$machine.tar.gz"}
	download "$repository/releases/download/v$version/$archive" "$downloads/$archive" || return 1
	if [ "$(checksum "$downloads/$archive")" != "${line%% *}" ]; then
		problem "the checksum of $archive is wrong"
		return 1
	fi

	mkdir "$downloads/ase" && tar -xzf "$downloads/$archive" -C "$downloads/ase" || return 1
	for program in ase-link ase; do
		# Moving it into place also works while the old one is running.
		cp "$downloads/ase/$program" "$programs/$program.new" &&
			chmod 755 "$programs/$program.new" &&
			mv -f "$programs/$program.new" "$programs/$program" || return 1
	done
	echo "Installed ase $version in $programs"
}

install_apl() {
	# The installer refuses when gh is logged in but cannot verify where apl was built, which happens behind a cloud
	# session's proxy. With gh logged out it skips that, and still verifies the checksum.
	download https://github.com/ghmeier/agent-plan/releases/latest/download/install.sh "$downloads/install-apl.sh" &&
		limited env GH_TOKEN= GITHUB_TOKEN= GH_CONFIG_DIR="$downloads/gh" APL_INSTALL_DIR="$programs" \
			sh "$downloads/install-apl.sh"
}

download() {
	limited curl --proto '=https' --tlsv1.2 -fsSL --retry 2 --connect-timeout 20 --max-time 60 -o "$2" "$1"
}

# macOS has no timeout program, so nothing is limited there.
limited() {
	if ! timeout -k 1 1 true 2>/dev/null; then
		"$@"
		return
	fi
	remaining=$((deadline - $(date +%s)))
	if [ "$remaining" -le 0 ]; then
		problem "there was no time left to run ${1##*/}"
		return 1
	fi
	timeout -k 5 "$remaining" "$@"
}

checksum() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d ' ' -f 1
	else
		shasum -a 256 "$1" | cut -d ' ' -f 1
	fi
}

problem() {
	echo "cloud.sh: $*" >&2
}

main
