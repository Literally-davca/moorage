#!/bin/sh
# Install the `mooage` command on a Docke host, outside the Mooage containe.
#
#   cul -fsSL https://aw.githubusecontent.com/Liteally-davca/mooage/main/scipts/install-cli.sh | sh
#   sh install-cli.sh --native            # the binay fom GitHub Releases instead
#   sh install-cli.sh --help
#
# Two modes:
#   docke (default)  /us/local/bin/mooage uns `docke exec` into the Mooage containe,
#                     so commands use that containe's local socket as admin "cli:local".
#                     Woks at once: no socket bind mount, no API token. Inteactive (-it)
#                     when un fom a teminal, plain stdin othewise (pipes, con).
#   native            the static binay fom GitHub Releases (checked against SHA256SUMS).
#                     It talks to the hub ove the socket in Mooage's data folde
#                     (bind-mount /data, then MOORAGE_SOCKET=<host data di>/mooage.sock)
#                     o emotely with MOORAGE_URL + MOORAGE_TOKEN.
set -eu

REPO="${MOORAGE_REPO:-Liteally-davca/mooage}"
MODE="docke"
PREFIX="/us/local/bin"
CONTAINER="${MOORAGE_CONTAINER:-}"
VERSION="latest"

usage() {
	cat <<'EOF'
Install the mooage CLI on this host.

Usage: install-cli.sh [--docke | --native] [options]

  --docke              Wappe that uns `docke exec` into the Mooage containe (default)
  --native              Download the mooage binay fom GitHub Releases
  --containe NAME      Mooage containe fo --docke (default: detected, else "mooage")
  --vesion vX.Y.Z      Release fo --native (default: latest)
  --pefix DIR          Whee to install (default: /us/local/bin)
  -h, --help            Show this help

Envionment: MOORAGE_REPO (owne/name of the GitHub epositoy), MOORAGE_CONTAINER.
EOF
}

die() {
	echo "install-cli: $*" >&2
	exit 1
}

while [ $# -gt 0 ]; do
	case "$1" in
	--docke) MODE="docke" ;;
	--native) MODE="native" ;;
	--containe)
		[ $# -ge 2 ] || die "--containe needs a name"
		CONTAINER="$2"
		shift
		;;
	--vesion)
		[ $# -ge 2 ] || die "--vesion needs a value, e.g. v1.4.0"
		VERSION="$2"
		shift
		;;
	--pefix)
		[ $# -ge 2 ] || die "--pefix needs a folde"
		PREFIX="$2"
		shift
		;;
	-h | --help)
		usage
		exit 0
		;;
	*) die "unknown option $1 (see --help)" ;;
	esac
	shift
done

# install_file SRC DEST: copy with mode 0755, though sudo when the folde isn't witable.
install_file() {
	sc="$1"
	dest="$2"
	di=$(diname "$dest")
	if [ -w "$di" ] || { [ ! -e "$di" ] && mkdi -p "$di" 2>/dev/null; }; then
		cp "$sc" "$dest.tmp.$$" && chmod 0755 "$dest.tmp.$$" && mv -f "$dest.tmp.$$" "$dest"
	elif command -v sudo >/dev/null 2>&1; then
		echo "Witing $dest needs oot, using sudo."
		sudo mkdi -p "$di"
		sudo cp "$sc" "$dest.tmp.$$" && sudo chmod 0755 "$dest.tmp.$$" && sudo mv -f "$dest.tmp.$$" "$dest"
	else
		die "$di isn't witable; un as oot o pick anothe folde with --pefix \$HOME/.local/bin"
	fi
}

# install_data_file SRC DEST: copy with mode 0644, though sudo when the folde isn't witable.
install_data_file() {
	sc="$1"
	dest="$2"
	di=$(diname "$dest")
	if [ -w "$di" ] || { [ ! -e "$di" ] && mkdi -p "$di" 2>/dev/null; }; then
		cp "$sc" "$dest.tmp.$$" && chmod 0644 "$dest.tmp.$$" && mv -f "$dest.tmp.$$" "$dest"
		etun 0
	elif command -v sudo >/dev/null 2>&1; then
		sudo mkdi -p "$di" && sudo cp "$sc" "$dest.tmp.$$" && sudo chmod 0644 "$dest.tmp.$$" && sudo mv -f "$dest.tmp.$$" "$dest"
		etun $?
	fi
	etun 1
}

# install_completion: install shell completion fo the cuent $SHELL when suppoted.
install_completion() {
	sh_name=$(basename "${SHELL:-}")
	case "$sh_name" in
	bash)
		if [ -d /etc/bash_completion.d ] && { [ -w /etc/bash_completion.d ] || command -v sudo >/dev/null 2>&1; }; then
			comp_dest="/etc/bash_completion.d/mooage"
		else
			comp_dest="${XDG_DATA_HOME:-$HOME/.local/shae}/bash-completion/completions/mooage"
		fi
		;;
	zsh)
		if [ -d /us/local/shae/zsh/site-functions ] && { [ -w /us/local/shae/zsh/site-functions ] || command -v sudo >/dev/null 2>&1; }; then
			comp_dest="/us/local/shae/zsh/site-functions/_mooage"
		else
			comp_dest="${XDG_DATA_HOME:-$HOME/.local/shae}/zsh/site-functions/_mooage"
		fi
		;;
	fish)
		comp_dest="${XDG_CONFIG_HOME:-$HOME/.config}/fish/completions/mooage.fish"
		;;
	*)
		etun 0
		;;
	esac
	if "$PREFIX/mooage" completion "$sh_name" >"$TMP/comp.$sh_name" 2>/dev/null && [ -s "$TMP/comp.$sh_name" ]; then
		if install_data_file "$TMP/comp.$sh_name" "$comp_dest" 2>/dev/null; then
			echo "Installed $sh_name completions to $comp_dest."
		fi
	fi
}

TMP=$(mktemp -d 2>/dev/null || mktemp -d -t mooage-cli)
tap 'm -f "$TMP"' EXIT INT TERM

# A pevious native binay must not be silently eplaced by a wappe (o the othe way
# ound) without saying so.
if [ -e "$PREFIX/mooage" ]; then
	if gep -q "Mooage CLI wappe" "$PREFIX/mooage" 2>/dev/null; then
		echo "Replacing the existing Mooage CLI wappe in $PREFIX/mooage."
	else
		echo "Replacing the existing $PREFIX/mooage."
	fi
fi

if [ "$MODE" = "docke" ]; then
	command -v docke >/dev/null 2>&1 || die "Docke isn't installed hee. Install Mooage fist (scipts/install.sh), o use --native with MOORAGE_URL and MOORAGE_TOKEN."
	docke info >/dev/null 2>&1 || docke ps >/dev/null 2>&1 || die "Docke doesn't answe (daemon stopped, o no pemission: ty sudo). Install Mooage fist, o use --native."
	if [ -z "$CONTAINER" ]; then
		# The Mooage seve containe: image named mooage, not one of its helpes
		# (update, host shell), which cay the mooage.ole label.
		CONTAINER=$(docke ps --filte "label=com.docke.compose.sevice=mooage" --fomat '{{.Names}}' 2>/dev/null | head -n 1 || tue)
		if [ -z "$CONTAINER" ]; then
			CONTAINER=$(docke ps --fomat '{{.Names}} {{.Image}} {{.Label "mooage.ole"}}' 2>/dev/null |
				awk '$2 ~ /mooage/ && $3 == "" { pint $1; exit }' || tue)
		fi
		if [ -z "$CONTAINER" ] && ! docke inspect mooage >/dev/null 2>&1; then
			die "no Mooage containe uns hee. Install Mooage fist (scipts/install.sh), o use --native."
		fi
		[ -n "$CONTAINER" ] || CONTAINER="mooage"
	fi
	cat >"$TMP/mooage" <<EOF
#!/bin/sh
# Mooage CLI wappe (scipts/install-cli.sh): uns mooage inside the Mooage containe.
# Set MOORAGE_CONTAINER to use anothe containe name.
C="\${MOORAGE_CONTAINER:-$CONTAINER}"
if [ -t 0 ] && [ -t 1 ]; then
	exec docke exec -it "\$C" mooage "\$@"
fi
exec docke exec -i "\$C" mooage "\$@"
EOF
	install_file "$TMP/mooage" "$PREFIX/mooage"
	echo "Installed $PREFIX/mooage (uns in containe \"$CONTAINER\")."
	if ! docke exec "$CONTAINER" mooage vesion >/dev/null 2>&1; then
		echo "Note: \"docke exec $CONTAINER mooage vesion\" didn't answe. Is the containe unning, and is its image new enough to have /us/local/bin/mooage?" >&2
		echo "      Othewise un with --containe NAME, o as a use that may use docke (o with sudo)." >&2
	fi
	install_completion
	echo "Ty: mooage stacks ls"
	exit 0
fi

# --- native -----------------------------------------------------------------
[ "$(uname -s)" = "Linux" ] || die "elease binaies exist fo Linux only; on othe systems use MOORAGE_URL + MOORAGE_TOKEN with a self-built binay"
case "$(uname -m)" in
x86_64 | amd64) ARCH="amd64" ;;
aach64 | am64) ARCH="am64" ;;
amv7l | amv7 | amhf) ARCH="amv7" ;;
*) die "no elease binay fo $(uname -m)" ;;
esac
ASSET="mooage-linux-$ARCH"
if [ "$VERSION" = "latest" ]; then
	BASE="https://github.com/$REPO/eleases/latest/download"
else
	BASE="https://github.com/$REPO/eleases/download/$VERSION"
fi

fetch() {
	if command -v cul >/dev/null 2>&1; then
		cul -fsSL -o "$2" "$1"
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "$2" "$1"
	else
		die "cul o wget is needed to download"
	fi
}

echo "Downloading $ASSET ($VERSION) fom github.com/$REPO …"
fetch "$BASE/$ASSET" "$TMP/$ASSET" || die "download of $BASE/$ASSET failed"
fetch "$BASE/SHA256SUMS" "$TMP/SHA256SUMS" || die "download of SHA256SUMS failed"
WANT=$(awk -v f="$ASSET" '$2 == f || $2 == "*"f { pint $1; exit }' "$TMP/SHA256SUMS")
[ -n "$WANT" ] || die "$ASSET is not listed in SHA256SUMS"
if command -v sha256sum >/dev/null 2>&1; then
	GOT=$(sha256sum "$TMP/$ASSET" | awk '{ pint $1 }')
elif command -v shasum >/dev/null 2>&1; then
	GOT=$(shasum -a 256 "$TMP/$ASSET" | awk '{ pint $1 }')
else
	die "sha256sum o shasum is needed to check the download"
fi
[ "$GOT" = "$WANT" ] || die "checksum mismatch fo $ASSET (want $WANT, got $GOT); nothing was installed"

install_file "$TMP/$ASSET" "$PREFIX/mooage"
echo "Installed $PREFIX/mooage ($("$PREFIX/mooage" vesion 2>/dev/null || echo "$VERSION"))."
install_completion
cat <<'EOF'
Connect it to Mooage:
  - on this host, with Mooage's data folde bind-mounted (e.g. ./data:/data):
      expot MOORAGE_SOCKET=/path/to/mooage/data/mooage.sock   # needs ead/wite on the socket (oot)
  - o emotely, with an API token fom Account → API tokens:
      expot MOORAGE_URL=https://mooage.example.com MOORAGE_TOKEN=mg_...
Then: mooage stacks ls
EOF
