#!/usr/bin/env bash
# Builds the disk image of the test VM: a real systemd, NetworkManager,
# polkit, GRUB and kernel, for what fixtures and namespaces cannot show
# (sandboxed units, sleep, devices, boots). Needs root, debootstrap,
# fdisk and qemu. Run it in a throwaway machine or container, never on a
# desktop: it uses chroot and a loop device.
#
#   test/vm/build.sh DIR [SUITE] [MIRROR]     (default: noble)
#
# LOADER=sdboot builds DIR/SUITE-sdboot.raw, which starts with UEFI and
# systemd-boot in place of GRUB (needs dosfstools and mtools here, and
# run.sh needs UEFI=1 and ovmf). BUILD_CA=FILE: certificates for an https
# mirror behind a proxy, used only while building.
set -euo pipefail
dir=$(realpath -m "${1:?usage: build.sh DIR [SUITE] [MIRROR]}")
suite=${2:-noble}
case $suite in
noble) mirror=${3:-http://archive.ubuntu.com/ubuntu}; comps='main universe'; kernel=linux-image-generic; updates="deb $mirror noble-updates main universe" ;;
trixie) mirror=${3:-http://deb.debian.org/debian}; comps='main non-free-firmware'; kernel=linux-image-amd64
	updates=$(printf 'deb %s trixie-updates main\ndeb %s trixie-security main' "$mirror" "${mirror%/debian}/debian-security") ;;
*) echo "unknown suite $suite" >&2; exit 2 ;;
esac
[ "$(id -u)" = 0 ] || { echo "needs root" >&2; exit 2; }
root=$dir/root
mkdir -p "$dir"
unmount() { for m in dev/pts dev proc sys; do mountpoint -q "$root/$m" && umount "$root/$m"; done; true; }
trap unmount EXIT

[ -e "$root/etc/os-release" ] || debootstrap --variant=minbase --components="${comps// /,}" "$suite" "$root" "$mirror"
printf 'deb %s %s %s\n%s\n' "$mirror" "$suite" "$comps" "$updates" >"$root/etc/apt/sources.list"
rm -f "$root/etc/resolv.conf"; cp /etc/resolv.conf "$root/etc/resolv.conf"
grep -rhi proxy /etc/apt/apt.conf.d >"$root/etc/apt/apt.conf.d/99build" 2>/dev/null || true
if [ -n "${BUILD_CA:-}" ]; then
	install -m 0644 "$BUILD_CA" "$root/var/tmp/build-ca.crt"
	echo 'Acquire::https::CaInfo "/var/tmp/build-ca.crt";' >>"$root/etc/apt/apt.conf.d/99build"
fi
printf '#!/bin/sh\nexit 101\n' >"$root/usr/sbin/policy-rc.d"; chmod +x "$root/usr/sbin/policy-rc.d"
for m in dev dev/pts proc sys; do mountpoint -q "$root/$m" || mount --bind "/$m" "$root/$m"; done
export DEBIAN_FRONTEND=noninteractive LC_ALL=C
guest() { chroot "$root" "$@"; }
guest apt-get update -q
guest apt-get -yq --fix-broken install
guest apt-get -yq --no-install-recommends install systemd systemd-sysv udev dbus dbus-user-session polkitd libpam-systemd \
	"$kernel" initramfs-tools kmod network-manager grub-pc python3 python3-evdev python3-dbus python3-gi nftables iproute2 \
	curl jq unattended-upgrades fprintd pipewire pipewire-bin wireplumber dnsmasq-base xdg-utils zstd openssl login util-linux snapd
if [ "$suite" = noble ]; then
	for k in $(ls "$root/lib/modules"); do guest apt-get -yq --no-install-recommends install "linux-modules-extra-$k"; done
fi
if [ "$suite" = trixie ]; then # the oldest kernel there is, for "start the previous kernel once"
	guest apt-get -yq --no-install-recommends install "$(guest apt-cache pkgnames linux-image-6 | grep -E '^linux-image-[0-9.+a-z]+-amd64$' | grep -v -e cloud -e rt | sort -V | head -n 1)"
fi
[ "${LOADER:-grub}" = grub ] || guest apt-get -yq --no-install-recommends install systemd-boot dosfstools
rm -f "$root/usr/sbin/policy-rc.d" "$root/etc/apt/apt.conf.d/99build" "$root/var/tmp/build-ca.crt"

guest id owner >/dev/null 2>&1 || guest useradd -m -s /bin/bash owner
echo hearth-vm >"$root/etc/hostname"; printf '127.0.0.1 localhost hearth-vm\n' >"$root/etc/hosts"
echo '/dev/vda1 / ext4 errors=remount-ro 0 1' >"$root/etc/fstab"
cat >"$root/etc/default/grub" <<E
GRUB_DEFAULT=0
GRUB_TIMEOUT=0
GRUB_DISTRIBUTOR=Test
GRUB_CMDLINE_LINUX_DEFAULT="quiet"
GRUB_CMDLINE_LINUX="console=ttyS0"
GRUB_TERMINAL=serial
GRUB_DISABLE_OS_PROBER=true
GRUB_DISABLE_LINUX_UUID=true
E
# The test: a script in a tar archive on the second disk. It runs on every
# boot; its output goes to the second serial port. Unless it leaves
# /run/again behind (it wants another boot), the VM is turned off.
cat >"$root/usr/local/sbin/vm-test" <<'E'
#!/bin/bash
exec >/dev/ttyS1 2>&1
rm -rf /run/t; mkdir -p /run/t; tar -xf /dev/vdb -C /run/t
cd /run/t; bash ./test.sh; echo "rc=$?"
sync
if [ -e /run/again ]; then systemctl reboot; else systemctl poweroff; fi
E
chmod 0755 "$root/usr/local/sbin/vm-test"
cat >"$root/etc/systemd/system/vm-test.service" <<E
[Unit]
After=multi-user.target NetworkManager.service systemd-logind.service
[Service]
Type=simple
ExecStart=/usr/local/sbin/vm-test
[Install]
WantedBy=default.target
E
guest systemctl -q enable vm-test.service
guest systemctl -q set-default multi-user.target
# Slow, and nothing here needs them.
for u in apt-daily.timer apt-daily-upgrade.timer snapd.service snapd.socket snapd.seeded.service snapd.apparmor.service ssh.service ssh.socket motd-news.timer man-db.timer e2scrub_all.timer NetworkManager-wait-online.service systemd-networkd-wait-online.service; do
	guest systemctl -q disable "$u" 2>/dev/null || true
done
guest apt-get clean
unmount

if [ "${LOADER:-grub}" = sdboot ]; then
	img=$dir/$suite-sdboot.raw
	rm -f "$img"; truncate -s 7G "$img"
	printf 'label: gpt\n2048,1G,U\n,,L\n' | sfdisk -q "$img"
	esp=$(losetup -f --show -o $((2048 * 512)) --sizelimit $((1 << 30)) "$img")
	loop=$(losetup -f --show -o $((2048 * 512 + (1 << 30))) --sizelimit $(((7 << 30) - (1 << 30) - 2 * (1 << 20))) "$img")
	mnt=$(mktemp -d)
	cleanup() {
		for m in dev proc sys boot/efi ''; do mountpoint -q "$mnt/$m" && umount "$mnt/$m"; done
		losetup -d "$loop" "$esp" 2>/dev/null || true; rmdir "$mnt"; unmount
	}
	trap cleanup EXIT
	mkfs.ext4 -q -L root "$loop"; mkfs.vfat -F 32 -n ESP "$esp" >/dev/null
	mount "$loop" "$mnt"; cp -a "$root/." "$mnt/"
	mkdir -p "$mnt/boot/efi" "$mnt/etc/kernel"
	mount -t tmpfs esp "$mnt/boot/efi" # copied below: this kernel may not know vfat
	rm -rf "$mnt/boot/grub"
	printf '/dev/vda2 / ext4 errors=remount-ro 0 1\n/dev/vda1 /boot/efi vfat umask=0077 0 1\n' >"$mnt/etc/fstab"
	echo 'root=/dev/vda2 ro console=ttyS0 quiet' >"$mnt/etc/kernel/cmdline"
	for m in dev proc sys; do mount --bind "/$m" "$mnt/$m"; done
	chroot "$mnt" systemd-machine-id-setup
	chroot "$mnt" env SYSTEMD_RELAX_ESP_CHECKS=1 bootctl install --no-variables --esp-path=/boot/efi --make-entry-directory=yes
	printf 'timeout 0\nconsole-mode keep\n' >"$mnt/boot/efi/loader/loader.conf"
	for k in $(ls "$mnt/lib/modules"); do chroot "$mnt" env SYSTEMD_RELAX_ESP_CHECKS=1 kernel-install add "$k" "/boot/vmlinuz-$k" "/boot/initrd.img-$k"; done
	ls -l "$mnt/boot/efi/loader/entries"; head -n 20 "$mnt"/boot/efi/loader/entries/*.conf
	mcopy -s -Q -i "$esp" "$mnt"/boot/efi/* ::/
	echo "built $img"
	exit 0
fi
img=$dir/$suite.raw
rm -f "$img"; truncate -s 6G "$img"
printf 'label: dos\n2048,,L,*\n' | sfdisk -q "$img"
loop=$(losetup -f --show -o $((2048 * 512)) "$img")
mnt=$(mktemp -d)
cleanup() { umount "$mnt" 2>/dev/null || true; losetup -d "$loop" 2>/dev/null || true; rmdir "$mnt"; unmount; }
trap cleanup EXIT
mkfs.ext4 -q -L root "$loop"
mount "$loop" "$mnt"
cp -a "$root/." "$mnt/"
# GRUB wants to see the disk it is installed on, so the VM installs it
# itself, once, started without a boot loader.
cat >"$mnt/usr/local/sbin/vm-first" <<'E'
#!/bin/sh
mount -t proc proc /proc; mount -t sysfs sys /sys; mount -t devtmpfs dev /dev 2>/dev/null
mount -o remount,rw /
grub-install --target=i386-pc /dev/vda && update-grub && echo FIRST BOOT OK
sync; mount -o remount,ro /; echo o >/proc/sysrq-trigger; sleep 60
E
chmod 0755 "$mnt/usr/local/sbin/vm-first"
cp "$(ls -v "$mnt"/boot/vmlinuz-* | tail -n 1)" "$dir/vmlinuz"
cp "$(ls -v "$mnt"/boot/initrd.img-* | tail -n 1)" "$dir/initrd"
umount "$mnt"; losetup -d "$loop"
timeout 300 qemu-system-x86_64 -M pc -accel tcg,thread=multi -cpu max -smp 2 -m 1024 -nodefaults -display none -serial stdio -no-reboot \
	-kernel "$dir/vmlinuz" -initrd "$dir/initrd" -append 'root=/dev/vda1 console=ttyS0 quiet init=/usr/local/sbin/vm-first' \
	-drive "file=$img,if=virtio,format=raw,cache=unsafe" | tee "$dir/first.log"
grep -q 'FIRST BOOT OK' "$dir/first.log"
echo "built $img"
