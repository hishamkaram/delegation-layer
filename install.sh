#!/usr/bin/env sh
set -eu

REPOSITORY="hishamkaram/delegation-layer"
REQUESTED_VERSION="${DELEGATION_LAYER_VERSION:-latest}"
INSTALL_DIR="${DELEGATION_LAYER_INSTALL_DIR:-$HOME/.local/bin}"

fail() {
  printf 'delegation-layer: %s\n' "$1" >&2
  exit 1
}

# Setup opts into exact-destination no-replace publication using its existing
# Node runtime. Ordinary shell/plugin installs retain their upgrade behavior.
PUBLISH_NODE=""
PUBLISH_HELPER=""
CHANNEL=shell
SOURCE=""
NODE=""
PACKAGED_CHECKSUMS=""
SHA256=""
if [ "${1:-}" = "--publish-no-replace" ]; then
  [ "$#" -ge 3 ] || fail "no-replace publication requires the Node runtime and helper paths"
  PUBLISH_NODE="$2"
  PUBLISH_HELPER="$3"
  case "$PUBLISH_NODE" in /*) ;; *) fail "publication runtime must be an absolute path" ;; esac
  case "$PUBLISH_HELPER" in /*) ;; *) fail "publication helper must be an absolute path" ;; esac
  shift 3
elif [ "${1:-}" = "--channel" ]; then
  [ "$#" -ge 6 ] && [ "$2" = npm ] && [ "$3" = --source ] && [ "$5" = --node ] || fail "expected an npm launcher source and runtime"
  CHANNEL=npm
  SOURCE="$4"
  NODE="$6"
  case "$NODE" in /*) ;; *) fail "expected the absolute npm runtime path" ;; esac
  case "$SOURCE" in
    /*/scripts/installer/cli/launch.mjs) PACKAGED_CHECKSUMS="${SOURCE%/scripts/installer/cli/launch.mjs}/release/checksums.txt" ;;
    *) fail "expected the absolute npm launcher path" ;;
  esac
  [ "$INSTALL_DIR" = "$HOME/.local/share/delegation-layer/installations/npm/bin" ] || fail "unexpected npm installation directory"
  [ "$REQUESTED_VERSION" != latest ] || fail "the npm launcher requires an exact release"
  shift 6
fi
if [ "$CHANNEL" = shell ] && [ "${1:-}" = "--checksums" ]; then
  [ "$#" -eq 2 ] || fail "expected the packaged checksums path"
  PACKAGED_CHECKSUMS="$2"
  shift 2
fi
[ "$CHANNEL" = npm ] || [ "$#" -eq 0 ] || fail "unknown installer argument"

for command_name in awk curl grep install mkdir mktemp rm tar uname; do
  command -v "$command_name" >/dev/null 2>&1 || fail "required command not found: $command_name"
done

case "$INSTALL_DIR" in
  /*) ;;
  *) fail "install directory must be an absolute path: $INSTALL_DIR" ;;
esac

if [ "$REQUESTED_VERSION" = "latest" ]; then
  latest_url="https://github.com/${REPOSITORY}/releases/latest"
  resolved_url="$(curl -fsSL --connect-timeout 5 --max-time 20 --retry 2 --retry-delay 1 --retry-max-time 30 -o /dev/null -w '%{url_effective}' "$latest_url")" || fail "could not resolve the latest release"
  VERSION="${resolved_url##*/}"
else
  VERSION="$REQUESTED_VERSION"
  case "$VERSION" in
    v*) ;;
    *) VERSION="v${VERSION}" ;;
  esac
fi

printf '%s\n' "$VERSION" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$' || \
  fail "invalid version: $VERSION"

case "$(uname -s)" in
  Linux) OS=Linux ;;
  Darwin) OS=Darwin ;;
  *) fail "unsupported operating system: $(uname -s)" ;;
esac

case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64 ;;
  arm64|aarch64) ARCH=arm64 ;;
  *) fail "unsupported architecture: $(uname -m)" ;;
esac

ARCHIVE="delegation-layer_${VERSION#v}_${OS}_${ARCH}.tar.gz"
RELEASE_URL="https://github.com/${REPOSITORY}/releases/download/${VERSION}"
TEMP_DIR=""
STAGE_DIR=""

cleanup() {
  status=$?
  trap '' HUP INT TERM
  trap - EXIT
  set +e
  [ -z "$STAGE_DIR" ] || rm -rf "$STAGE_DIR"
  [ -z "$TEMP_DIR" ] || rm -rf "$TEMP_DIR"
  exit "$status"
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
TEMP_PARENT="${TMPDIR:-/tmp}"
case "$TEMP_PARENT" in /*) ;; *) fail "temporary directory must be absolute" ;; esac
TEMP_DIR="$(mktemp -d "${TEMP_PARENT%/}/delegation-layer.XXXXXXXX")"

# The archive is about 45 MB, so a slow connection needs minutes.
curl -fsSL --connect-timeout 5 --max-time 600 --retry 2 --retry-delay 1 --retry-max-time 30 -o "$TEMP_DIR/$ARCHIVE" "$RELEASE_URL/$ARCHIVE" || \
  fail "could not download $ARCHIVE"
archive_checksum() {
  awk -v archive="$ARCHIVE" '
    $2 == archive {
      count++
      if (length($1) != 64 || $1 !~ /^[[:xdigit:]]+$/ || $0 != $1 "  " archive) exit 1
      checksum = tolower($1)
    }
    END { if (count != 1 || !checksum) exit 1; print checksum }
  ' < "$1"
}

if [ -n "$PACKAGED_CHECKSUMS" ]; then
  [ -f "$PACKAGED_CHECKSUMS" ] && [ ! -L "$PACKAGED_CHECKSUMS" ] || fail "missing npm release checksums"
  SHA256="$(archive_checksum "$PACKAGED_CHECKSUMS")" || fail "invalid npm checksum entry for $ARCHIVE"
fi
if [ "$CHANNEL" = shell ]; then
  curl -fsSL --connect-timeout 5 --max-time 20 --retry 2 --retry-delay 1 --retry-max-time 30 -o "$TEMP_DIR/checksums.txt" "$RELEASE_URL/checksums.txt" || \
    fail "could not download checksums.txt"
  DOWNLOADED="$(archive_checksum "$TEMP_DIR/checksums.txt")" || fail "invalid checksum entry for $ARCHIVE"
  [ "$DOWNLOADED" = "${SHA256:-$DOWNLOADED}" ] || fail "npm and release checksums disagree for $ARCHIVE"
  SHA256="$DOWNLOADED"
fi
CHECKSUM_LINE="$SHA256  $ARCHIVE"

(
  cd "$TEMP_DIR" || fail "could not open the download directory"
  if command -v sha256sum >/dev/null 2>&1; then
    printf '%s\n' "$CHECKSUM_LINE" | sha256sum -c - >&2 || fail "checksum verification failed"
  elif command -v shasum >/dev/null 2>&1; then
    printf '%s\n' "$CHECKSUM_LINE" | shasum -a 256 -c - >&2 || fail "checksum verification failed"
  else
    fail "sha256sum or shasum is required for checksum verification"
  fi
  tar -xzf "$ARCHIVE" -C "$TEMP_DIR" delegate delegate-run pueue pueued || fail "could not extract $ARCHIVE"
)
for binary in delegate delegate-run pueue pueued; do
  [ -f "$TEMP_DIR/$binary" ] && [ -x "$TEMP_DIR/$binary" ] && [ ! -L "$TEMP_DIR/$binary" ] || \
    fail "release archive does not contain executable $binary"
done

if [ "$CHANNEL" = npm ] && [ "${1:-}" = --first-use ]; then
  shift
  "$TEMP_DIR/delegate" --npm-bootstrap "$INSTALL_DIR" "$SOURCE" "$NODE" "$TEMP_DIR/$ARCHIVE" "$SHA256" -- "$@"
  exit 0
fi

# Fresh and replacement installs use the same activation owner. Setup alone
# requires create-only publication so a racing installation cannot be upgraded.
if [ -z "$PUBLISH_NODE" ]; then
  set -- upgrade --archive "$TEMP_DIR/$ARCHIVE" --archive-sha256 "$SHA256" --install-dir "$INSTALL_DIR" --channel "$CHANNEL" "$@"
  if [ -n "$SOURCE" ]; then set -- "$@" --source "$SOURCE" --node "$NODE"; fi
  "$TEMP_DIR/delegate" "$@"
  if [ "$CHANNEL" = shell ]; then
    case ":${PATH:-}:" in
      *:"$INSTALL_DIR":*) ;;
      *) printf 'Add %s to PATH if it is not already there.\n' "$INSTALL_DIR" ;;
    esac
  fi
  exit 0
fi

mkdir -p "$INSTALL_DIR"
STAGE_DIR="$(mktemp -d "$INSTALL_DIR/.delegation-layer-stage.XXXXXX")" || \
  fail "could not create an installation staging directory"
for binary in delegate delegate-run pueue pueued; do
  [ -f "$TEMP_DIR/$binary" ] || fail "release archive does not contain $binary"
  install -m 0755 "$TEMP_DIR/$binary" "$STAGE_DIR/$binary" || \
    fail "could not stage $binary"
done

for binary in delegate delegate-run pueue pueued; do
  [ -x "$STAGE_DIR/$binary" ] || fail "staged release bundle does not contain executable $binary"
done

# Publish staged files only after the complete bundle has been downloaded,
# verified, extracted, and checked. Keep delegate last so a fresh install never
# exposes the control command before its runner and supervisor are ready.
"$PUBLISH_NODE" "$PUBLISH_HELPER" "$STAGE_DIR" "$INSTALL_DIR" || \
  fail "fresh CLI publication stopped; inspect the reported roles or choose an empty install directory"
rm -rf "$STAGE_DIR"
STAGE_DIR=""

printf 'Installed delegation-layer CLI and bundled supervisor %s in %s\n' "$VERSION" "$INSTALL_DIR"
case ":${PATH:-}:" in
  *:"$INSTALL_DIR":*) ;;
  *) printf 'Add %s to PATH if it is not already there.\n' "$INSTALL_DIR" ;;
esac
