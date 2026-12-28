#!/usr/bin/env bash
# Runs as root inside the temporary VM started by build.sh.
# Installs all tools and prints THROWBOX_BUILD_OK if every step worked.
set -Eeuo pipefail
trap 'echo "provision.sh: line $LINENO failed: $BASH_COMMAND"' ERR

here=$(dirname "$(readlink -f "$0")")
key=/etc/apt/keyrings/claude-code.asc
# From https://code.claude.com/docs/en/setup
key_fingerprint=31DDDE24DDFAB679F42D7BD2BAA929FF1A7ECACE

export DEBIAN_FRONTEND=noninteractive
apt_install() { apt-get install -qq -y --no-install-recommends "$@" < /dev/null; }

echo "== Install packages"
apt-get update -q
apt-get upgrade -qq -y < /dev/null
apt_install ca-certificates curl gnupg
mapfile -t packages < <(grep -vE '^[[:space:]]*(#|$)' "$here/packages.txt")
apt_install "${packages[@]}"

echo "== Install Claude Code from Anthropic's signed repository"
install -d -m 0755 /etc/apt/keyrings
curl -fsSL -o "$key" https://downloads.claude.ai/keys/claude-code.asc
found=$(gpg --show-keys --with-colons "$key" |
    awk -F: '$1 == "pub" { p = 1 } $1 == "fpr" && p { print $10; p = 0 }')
if [[ $found != "$key_fingerprint" ]]; then
    echo "Wrong signing key for Claude Code: $found"
    exit 1
fi
echo "deb [signed-by=$key] https://downloads.claude.ai/claude-code/apt/stable stable main" \
    > /etc/apt/sources.list.d/claude-code.list
apt-get update -q
apt_install claude-code

echo "== Create the user"
# Claude Code refuses to skip permission prompts as root, so it gets its own
# user, which may do everything through sudo.
useradd --create-home --shell /bin/bash claude
echo 'claude ALL=(ALL) NOPASSWD:ALL' > /etc/sudoers.d/claude
chmod 0440 /etc/sudoers.d/claude

echo "== Git identity for Claude's commits"
git config --system user.name claude
git config --system user.email noreply@anthropic.com
git config --system init.defaultBranch main

echo "== Check"
[[ $(sudo -u claude git config user.name) == claude ]]
modinfo virtiofs > /dev/null                      # shared folders
modinfo vmw_vsock_virtio_transport > /dev/null    # connection to the host
sudo -u claude sudo -n true
sudo -u claude claude --version
git --version
python3 --version
node --version
gcc --version | head -n 1

echo "== Clean up"
apt-get clean
rm -rf /var/lib/apt/lists/*
rm -f /etc/ssh/ssh_host_*        # every box creates its own
truncate -s 0 /etc/machine-id    # every box gets its own
fstrim -a || true
sync

echo THROWBOX_BUILD_OK
