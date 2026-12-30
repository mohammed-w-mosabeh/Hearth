#!/usr/bin/env bash
# Builds a reference machine for the restore point tests (docs/specs/plus.md,
# section B) from the system that build.sh made. Needs root, like build.sh, and
# the same care: chroot and loop devices, never on a desktop.
#
#   test/vm/layouts.sh DIR LAYOUT     DIR is build.sh's, after "build.sh DIR trixie"
#
# l1: a 20 GB ext4 root that is nearly full, a separate ext4 /home of 60 GB,
#     /opt and /var/lib/flatpak bind-mounted from folders in /home, and
#     Docker's data-root in /home. The image is sparse: the space is not used.
# l2: what Debian's installer makes of Btrfs: one file system, @rootfs.
# l3: Btrfs with @ and @home, as snapper and Timeshift users have it.
# l4: UEFI, one ext4 root and a /boot of its own. run.sh needs UEFI=1.
# bk: not a reference machine: a small root and two empty partitions beside it,
#     with restic, udisks2, NTFS and LUKS, for tests/backups.sh.
#
# The first run adds Docker, snapper, Timeshift and the other tools to DIR/root.
# BUILD_CA=FILE as for build.sh.
set -euo pipefail
dir=$(realpath "${1:?usage: layouts.sh DIR l1|l2|l3|l4|bk}"); layout=${2:?usage: layouts.sh DIR l1|l2|l3|l4|bk}
root=$dir/root
[ "$(id -u)" = 0 ] || { echo "needs root" >&2; exit 2; }
[ -e "$root/usr/local/sbin/vm-test" ] || { echo "$root is not a finished system of build.sh" >&2; exit 2; }
img=$dir/$layout.raw
device=/dev/vda1 flags='' install='grub-install --target=i386-pc /dev/vda'
G=$((1 << 30))
mnt=$(mktemp -d)
loops=()

add() { # add PACKAGE...: into DIR/root
	unmount() { for m in dev/pts dev proc sys; do mountpoint -q "$root/$m" && umount "$root/$m"; done; true; }
	trap unmount EXIT
	for m in dev dev/pts proc sys; do mountpoint -q "$root/$m" || mount --bind "/$m" "$root/$m"; done
	cp /etc/resolv.conf "$root/etc/resolv.conf"
	if [ -n "${BUILD_CA:-}" ]; then
		install -m 0644 "$BUILD_CA" "$root/var/tmp/build-ca.crt"
		echo 'Acquire::https::CaInfo "/var/tmp/build-ca.crt";' >"$root/etc/apt/apt.conf.d/99build"
	fi
	printf '#!/bin/sh\nexit 101\n' >"$root/usr/sbin/policy-rc.d"; chmod +x "$root/usr/sbin/policy-rc.d"
	DEBIAN_FRONTEND=noninteractive LC_ALL=C chroot "$root" sh -c 'apt-get -q update && apt-get -yq --no-install-recommends install "$@" && apt-get clean' add "$@"
	rm -f "$root/usr/sbin/policy-rc.d" "$root/etc/apt/apt.conf.d/99build" "$root/var/tmp/build-ca.crt"
	unmount
	trap - EXIT
}
if [ $layout = bk ]; then
	[ -e "$root/usr/libexec/docker/cli-plugins/docker-compose" ] || add restic udisks2 ntfs-3g cryptsetup-bin sqlite3 fdisk e2fsprogs docker.io docker-cli docker-compose busybox-static
elif [ ! -e "$root/usr/bin/docker" ]; then
	add docker.io docker-cli snapper timeshift rsync btrfs-progs dosfstools busybox-static grub-efi-amd64-bin
fi
cleanup() {
	umount -R "$mnt" 2>/dev/null || true
	for l in "${loops[@]}"; do losetup -d "$l" 2>/dev/null || true; done
	rmdir "$mnt"
}
trap cleanup EXIT
loop() { # loop OFFSET SIZE: a loop device over that part of the image, in $dev
	dev=$(losetup -f --show -o "$1" --sizelimit "$2" "$img"); loops+=("$dev")
}

case $layout in
l1)
	rm -f "$img"; truncate -s $((81 * G)) "$img"
	printf 'label: dos\nstart=2048,size=%d,type=83,bootable\nsize=%d,type=83\n' $((20 * G / 512)) $((60 * G / 512)) | sfdisk -q "$img"
	loop $((2048 * 512)) $((20 * G)); sys=$dev
	loop $((2048 * 512 + 20 * G)) $((60 * G)); home=$dev
	mkfs.ext4 -q -L root "$sys"; mkfs.ext4 -q -L home "$home"
	mount "$sys" "$mnt"; mkdir "$mnt/home"; mount "$home" "$mnt/home"
	cp -a "$root/." "$mnt/"
	mkdir -p "$mnt"/home/system/{opt,flatpak,docker} "$mnt/opt" "$mnt/var/lib/flatpak" "$mnt/etc/docker"
	cat >"$mnt/etc/fstab" <<-E
		LABEL=root / ext4 errors=remount-ro 0 1
		LABEL=home /home ext4 defaults 0 2
		/home/system/opt /opt none bind 0 0
		/home/system/flatpak /var/lib/flatpak none bind 0 0
	E
	echo '{ "data-root": "/home/system/docker" }' >"$mnt/etc/docker/daemon.json"
	# Nearly full: 1.5 GB are left. The blocks are reserved, not written.
	free=$(($(stat -f -c '%a * %S' "$mnt")))
	fallocate -l $((free - 3 * G / 2)) "$mnt/var/log/filler"
	;;
bk)
	rm -f "$img"; truncate -s $((16 * G)) "$img"
	printf 'label: dos\nstart=2048,size=%d,type=83,bootable\nsize=%d,type=83\ntype=83\n' $((10 * G / 512)) $((3 * G / 512)) | sfdisk -q "$img"
	loop $((2048 * 512)) $((10 * G)); sys=$dev
	mkfs.ext4 -q -L root "$sys"; mount "$sys" "$mnt"
	cp -a "$root/." "$mnt/"
	echo 'LABEL=root / ext4 errors=remount-ro 0 1' >"$mnt/etc/fstab"
	;;
l2 | l3)
	rm -f "$img"; truncate -s $((24 * G)) "$img"
	printf 'label: dos\nstart=2048,type=83,bootable\n' | sfdisk -q "$img"
	loop $((2048 * 512)) $((24 * G - (1 << 20))); sys=$dev
	mount --bind /dev "$root/dev"; mount --bind /proc "$root/proc"
	chroot "$root" mkfs.btrfs -q -L root "$sys"
	umount "$root/dev" "$root/proc"
	top=@; [ $layout = l3 ] || top=@rootfs
	mount "$sys" "$mnt"; btrfs() { chroot "$root" /usr/bin/btrfs "$@"; }
	mkdir -p "$root/mnt"; mount --bind "$mnt" "$root/mnt"
	btrfs -q subvolume create "/mnt/$top"
	[ $layout = l2 ] || btrfs -q subvolume create /mnt/@home
	umount "$root/mnt" "$mnt"
	mount -o "subvol=$top" "$sys" "$mnt"
	uuid=$(blkid -s UUID -o value "$sys")
	echo "UUID=$uuid / btrfs defaults,subvol=$top 0 0" >"$dir/fstab"
	if [ $layout = l3 ]; then
		mkdir "$mnt/home"; mount -o subvol=@home "$sys" "$mnt/home"
		echo "UUID=$uuid /home btrfs defaults,subvol=@home 0 0" >>"$dir/fstab"
	fi
	cp -a "$root/." "$mnt/"; mv "$dir/fstab" "$mnt/etc/fstab"
	flags=" rootflags=subvol=$top"
	;;
l4)
	rm -f "$img"; truncate -s $((24 * G)) "$img"
	printf 'label: gpt\nstart=2048,size=512M,type=U\nsize=1G,type=L\ntype=L\n' | sfdisk -q "$img"
	loop $((2048 * 512)) $((G / 2)); esp=$dev
	loop $((2048 * 512 + G / 2)) $G; boot=$dev
	loop $((2048 * 512 + 3 * G / 2)) $((24 * G - 3 * G / 2 - 2 * (1 << 20))); sys=$dev
	mkfs.vfat -F 32 -n ESP "$esp" >/dev/null; mkfs.ext4 -q -L boot "$boot"; mkfs.ext4 -q -L root "$sys"
	mount "$sys" "$mnt"; mkdir "$mnt/boot"; mount "$boot" "$mnt/boot"
	cp -a "$root/." "$mnt/"; mkdir -p "$mnt/boot/efi"
	{
		echo "UUID=$(blkid -s UUID -o value "$sys") / ext4 errors=remount-ro 0 1"
		echo "UUID=$(blkid -s UUID -o value "$boot") /boot ext4 defaults 0 2"
		echo "UUID=$(blkid -s UUID -o value "$esp") /boot/efi vfat umask=0077 0 1"
	} >"$mnt/etc/fstab"
	device=/dev/vda3 install='mount /dev/vda2 /boot && mount /dev/vda1 /boot/efi && grub-install --target=x86_64-efi --efi-directory=/boot/efi --no-nvram --removable'
	;;
*) echo "unknown layout $layout" >&2; exit 2 ;;
esac

# GRUB installs itself from inside, once, as in build.sh.
cat >"$mnt/usr/local/sbin/vm-first" <<E
#!/bin/sh
mount -t proc proc /proc; mount -t sysfs sys /sys; mount -t devtmpfs dev /dev 2>/dev/null
mount -o remount,rw /
$install && update-grub && echo FIRST BOOT OK
sync; umount -a -t vfat,ext4 2>/dev/null; mount -o remount,ro /; echo o >/proc/sysrq-trigger; sleep 60
E
chmod 0755 "$mnt/usr/local/sbin/vm-first"
cp "$(ls -v "$mnt"/boot/vmlinuz-* | tail -n 1)" "$dir/vmlinuz"
cp "$(ls -v "$mnt"/boot/initrd.img-* | tail -n 1)" "$dir/initrd"
umount -R "$mnt"
for l in "${loops[@]}"; do losetup -d "$l"; done
loops=()
accel=tcg,thread=multi; cpu=max; [ -w /dev/kvm ] && accel=kvm cpu=host
timeout 300 qemu-system-x86_64 -M pc -accel "$accel" -cpu "$cpu" -smp 2 -m 1024 -nodefaults -display none -serial stdio -no-reboot \
	-kernel "$dir/vmlinuz" -initrd "$dir/initrd" -append "root=$device$flags console=ttyS0 quiet init=/usr/local/sbin/vm-first" \
	-drive "file=$img,if=virtio,format=raw,cache=unsafe" | tee "$dir/first.log"
grep -q 'FIRST BOOT OK' "$dir/first.log"
echo "built $img"
