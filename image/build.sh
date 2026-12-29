#!/usr/bin/env bash
# Builds the base image that every throwbox is a thin copy of.
#
# 1. Downloads the official Debian 13 cloud image and compares its checksum.
# 2. Starts it in a temporary VM, where provision.sh installs the tools.
# 3. Keeps the result only if every step worked.
#
# Runs as a normal user. Result: ~/.local/share/throwbox/base.qcow2
set -euo pipefail

here=$(dirname "$(readlink -f "$0")")
data=${THROWBOX_DATA:-${XDG_DATA_HOME:-$HOME/.local/share}/throwbox}
kvm=${THROWBOX_KVM:-/dev/kvm}    # changed only by the tests
url=https://cloud.debian.org/images/cloud/trixie/latest
debian="debian-13-genericcloud-amd64.qcow2"
log=$data/build.log          # output of provision.sh
boot_log=$data/boot.log      # messages of the VM itself

fail() { echo "build.sh: $*" >&2; exit 1; }

[[ $(id -u) != 0 ]] || fail "please run this as a normal user, not as root"
for tool in curl sha512sum qemu-img qemu-system-x86_64 xorriso; do
    command -v "$tool" > /dev/null || fail "$tool is missing, please install it"
done
[[ -r $kvm && -w $kvm ]] || fail "no access to $kvm (is virtualization enabled in the BIOS, and are you in the kvm group?)"

mkdir -p "$data"
work=$(mktemp -d "$data/build.XXXXXX")
trap 'rm -rf "$work"' EXIT

echo "== Download Debian"
curl -fL -sS -o "$work/SHA512SUMS" "$url/SHA512SUMS"
grep "  $debian\$" "$work/SHA512SUMS" > "$work/checksum" || fail "no checksum found for $debian"
matches() { (cd "$1" && sha512sum --check --status "$work/checksum" 2> /dev/null); }
if matches "$data"; then
    echo "Already downloaded."
else
    curl -fL --progress-bar -o "$work/$debian" "$url/$debian"
    matches "$work" || fail "the checksum of the Debian image is wrong"
    mv "$work/$debian" "$data/$debian"
fi

echo "== Install the tools in a temporary VM (takes a few minutes)"
qemu-img convert -O qcow2 "$data/$debian" "$work/disk.qcow2"
qemu-img resize -q "$work/disk.qcow2" 40G    # upper limit, grows as needed

cp "$here/provision.sh" "$here/packages.txt" "$work/"
echo "instance-id: throwbox-build" > "$work/meta-data"
cat > "$work/user-data" <<'END'
#cloud-config
users: []
runcmd:
  - mkdir -p /run/seed
  - mount -o ro /dev/disk/by-label/cidata /run/seed
  - bash /run/seed/provision.sh > /dev/ttyS1 2>&1
  - poweroff
END
xorriso -as mkisofs -quiet -V cidata -J -r -o "$work/seed.iso" \
    "$work/user-data" "$work/meta-data" "$work/provision.sh" "$work/packages.txt"

# The first serial port belongs to the VM's boot messages and login prompt,
# the second one to provision.sh.
# "-vga std": without a graphics card, Debian's boot loader resets the VM.
timeout --foreground 30m qemu-system-x86_64 \
    -machine q35,accel=kvm -cpu host -smp 4 -m 4G \
    -nodefaults -vga std -display none -no-reboot \
    -serial "file:$boot_log" -serial stdio \
    -drive "file=$work/disk.qcow2,if=virtio,format=qcow2,discard=unmap" \
    -drive "file=$work/seed.iso,if=virtio,format=raw,readonly=on" \
    -nic user,model=virtio-net-pci \
    -device virtio-rng-pci \
    < /dev/null | tee "$log" || fail "the VM stopped with an error, see $log"
grep -q THROWBOX_BUILD_OK "$log" || fail "installing the tools failed, see $log and $boot_log"

echo "== Save the image"
# Existing boxes need the image they were made from, so never overwrite one.
image=base-$(date +%Y%m%d-%H%M%S).qcow2
qemu-img convert -O qcow2 "$work/disk.qcow2" "$work/$image"
chmod 0444 "$work/$image"
mv "$work/$image" "$data/$image"
ln -sfn "$image" "$data/base.qcow2"
echo "Done: $data/$image"
