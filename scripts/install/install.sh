#!/bin/sh
# Installs the Elsehost CLI, eh, on macOS and Linux.
#
#   curl -fsSL https://github.com/rocketbyte/offload-releases/releases/latest/download/install.sh | sh
#
# Environment (the OFFLOAD_ names from before the rename work too):
#   ELSEHOST_VERSION      Version to install, such as 0.26.0 (default: latest).
#   ELSEHOST_INSTALL_DIR  Where the versions are kept
#                         (default: ~/.local/share/offload).
#   ELSEHOST_BIN_DIR      Where the commands go (default: ~/.local/bin).
#
# Each version goes in its own folder with its agent bundle. The commands eh,
# elsehost and offload in the bin folder link to the current one, so
# upgrading never leaves a CLI next to agents of another version. The
# Elsehost desktop app uses the same links: whichever installs the newer
# version owns them. An eh or elsehost that belongs to another program is
# left alone.
#
# Downloads are checked against the release's SHA256SUMS. Nothing runs as
# root and nothing outside the two folders above is changed.

set -eu

repository="rocketbyte/offload-releases"
install_dir="${ELSEHOST_INSTALL_DIR:-${OFFLOAD_INSTALL_DIR:-${HOME}/.local/share/offload}}"
bin_dir="${ELSEHOST_BIN_DIR:-${OFFLOAD_BIN_DIR:-${HOME}/.local/bin}}"

say() { printf '%s\n' "$*"; }
fail() { printf 'eh install: %s\n' "$*" >&2; exit 1; }

need() { command -v "$1" >/dev/null 2>&1 || fail "$1 is required"; }
need uname
need tar
need mkdir
need ln

if command -v curl >/dev/null 2>&1; then
  download() { curl -fsSL --proto '=https' --tlsv1.2 --retry 3 -o "$2" "$1"; }
  final_url() { curl -fsSLI --proto '=https' --tlsv1.2 -o /dev/null -w '%{url_effective}' "$1"; }
elif command -v wget >/dev/null 2>&1; then
  download() { wget -q --https-only -O "$2" "$1"; }
  final_url() { wget -q --https-only --max-redirect=5 --server-response --spider "$1" 2>&1 | awk '/^  Location: /{l=$2} END{print l}'; }
else
  fail "curl or wget is required"
fi

if command -v sha256sum >/dev/null 2>&1; then
  sha256() { sha256sum "$1" | awk '{print $1}'; }
elif command -v shasum >/dev/null 2>&1; then
  sha256() { shasum -a 256 "$1" | awk '{print $1}'; }
else
  fail "sha256sum or shasum is required"
fi

case "$(uname -s)" in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  *) fail "unsupported system $(uname -s); on Windows, use install.ps1" ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) fail "unsupported processor $(uname -m)" ;;
esac
# A shell under Rosetta reports x86_64 on Apple silicon; use the native build.
if [ "${os}" = darwin ] && [ "${arch}" = amd64 ] && [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || echo 0)" = 1 ]; then
  arch=arm64
fi

version="${ELSEHOST_VERSION:-${OFFLOAD_VERSION:-}}"
version="${version#v}"
if [ -z "${version}" ]; then
  # The latest release redirects to its tag, which avoids the API's rate limit.
  latest="$(final_url "https://github.com/${repository}/releases/latest")" || fail "unable to find the latest release"
  version="${latest##*/v}"
  case "${version}" in
    "" | */*) fail "unable to find the latest release" ;;
  esac
fi

bundle="offload_${os}_${arch}_v${version}.tar.gz"
base="https://github.com/${repository}/releases/download/v${version}"

work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT INT TERM

say "Downloading Elsehost CLI ${version} for ${os}/${arch}..."
download "${base}/${bundle}" "${work}/${bundle}" || fail "unable to download ${bundle}"
download "${base}/SHA256SUMS" "${work}/SHA256SUMS" || fail "unable to download SHA256SUMS"

expected="$(awk -v name="${bundle}" '$2 == name || $2 == "*" name {print $1}' "${work}/SHA256SUMS")"
[ -n "${expected}" ] || fail "SHA256SUMS has no entry for ${bundle}"
actual="$(sha256 "${work}/${bundle}")"
[ "${actual}" = "${expected}" ] || fail "checksum mismatch for ${bundle}"

target="${install_dir}/${version}"
mkdir -p "${work}/unpacked"
tar -xzf "${work}/${bundle}" -C "${work}/unpacked"
# Bundles from before the rename have offload instead of eh.
executable=eh
[ -f "${work}/unpacked/eh" ] || executable=offload
[ -f "${work}/unpacked/${executable}" ] && [ -f "${work}/unpacked/offload-agents.tar.gz" ] || fail "${bundle} is incomplete"
chmod 755 "${work}/unpacked/${executable}"

mkdir -p "${install_dir}" "${bin_dir}"
rm -rf "${target}.partial"
mv "${work}/unpacked" "${target}.partial"
rm -rf "${target}"
mv "${target}.partial" "${target}"

# offload: a copy installed by hand is kept as offload.old, in case it's
# wanted.
legacy="${bin_dir}/offload"
if [ -e "${legacy}" ] && [ ! -L "${legacy}" ]; then
  mv "${legacy}" "${legacy}.old"
  [ -f "${bin_dir}/offload-agents.tar.gz" ] && mv "${bin_dir}/offload-agents.tar.gz" "${bin_dir}/offload-agents.tar.gz.old"
  say "Moved the existing ${legacy} to ${legacy}.old."
fi
ln -sfn "${target}/${executable}" "${legacy}"

# eh and elsehost: linked unless another program already has the name.
ours() {
  [ ! -e "$1" ] && [ ! -L "$1" ] && return 0
  [ -L "$1" ] || return 1
  case "$(readlink "$1")" in "${install_dir}"/*) return 0 ;; esac
  return 1
}
installed=""
for name in eh elsehost; do
  if ours "${bin_dir}/${name}"; then
    ln -sfn "${target}/${executable}" "${bin_dir}/${name}"
    installed="${installed} ${name}"
  else
    say "Left ${bin_dir}/${name} alone: it belongs to another program."
  fi
done
case " ${installed} " in
  *" eh "*) command_name=eh ;;
  *" elsehost "*) command_name=elsehost ;;
  *) command_name=offload ;;
esac
link="${bin_dir}/${command_name}"

# Keep the two newest versions, so that a daemon still running from the
# previous one keeps its files until it's restarted.
list_versions() {
  for dir in "${install_dir}"/[0-9]*; do
    name="${dir##*/}"
    if [ -d "${dir}" ] && [ "${name%.partial}" = "${name}" ]; then
      printf '%s\n' "${name}"
    fi
  done
}
versions="$(list_versions | sort -t. -k1,1n -k2,2n -k3,3n)"
count="$(printf '%s\n' "${versions}" | grep -c . || true)"
if [ "${count}" -gt 2 ]; then
  printf '%s\n' "${versions}" | awk -v count="${count}" 'NR <= count - 2' | while IFS= read -r old; do
    [ "${old}" = "${version}" ] || rm -rf "${install_dir:?}/${old}"
  done
fi

say "Installed Elsehost CLI ${version}:${installed} offload (in ${bin_dir})"

# The background daemon must be the CLI's version. Restarting it is safe:
# running projects' sync and forwarding sessions are saved and resume.
if "${link}" daemon stop >/dev/null 2>&1; then
  "${link}" daemon start >/dev/null 2>&1 || true
  say "Restarted the background service; running projects reconnect on their own."
fi

case ":${PATH}:" in
  *":${bin_dir}:"*)
    # Another program earlier on the PATH would run instead of this one.
    found="$(command -v "${command_name}" 2>/dev/null || true)"
    if [ -n "${found}" ] && [ "${found}" != "${link}" ]; then
      say "Note: ${found} comes first on your PATH, so ${command_name} runs it. Use ${link}."
    fi
    say "Run: ${command_name} --help"
    ;;
  *)
    say ""
    say "${bin_dir} isn't on your PATH. Add it, then open a new terminal:"
    case "${SHELL:-}" in
      */zsh) say "  echo 'export PATH=\"${bin_dir}:\$PATH\"' >> ~/.zshrc" ;;
      */fish) say "  fish_add_path ${bin_dir}" ;;
      *) say "  echo 'export PATH=\"${bin_dir}:\$PATH\"' >> ~/.profile" ;;
    esac
    ;;
esac
