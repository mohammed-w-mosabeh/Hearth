#!/usr/bin/env bash
# Boots the test VM (see build.sh) with one test and prints what it says.
# The image is not changed: writes go to a throwaway layer.
#
#   test/vm/run.sh IMAGE TEST.sh [FILE...]    files land beside the test
#
# TIMEOUT (seconds, default 600), KEEP=file keeps the boot log, UEFI=1
# starts with UEFI firmware (ovmf). DRIVER=script.py is started with a socket
# that is the machine's first serial port, and one that is QEMU's monitor: it types at the console, in GRUB's
# menu and wherever no test can run. USB=SIZE adds an empty USB disk (sda).
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
image=$(realpath "${1:?usage: run.sh IMAGE TEST.sh [FILE...]}"); test=$(realpath "$2"); shift 2
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
mkdir "$work/t"
cp "$test" "$work/t/test.sh"; cp "$here/lib.sh" "$work/t/"
for f in "$@"; do cp -r "$f" "$work/t/"; done
tar -C "$work/t" -cf "$work/t.tar" .; truncate -s %512 "$work/t.tar"
qemu-img create -q -f qcow2 -F raw -b "$image" "$work/disk.qcow2"
accel=tcg,thread=multi; cpu=max; [ -w /dev/kvm ] && accel=kvm cpu=host
uefi=()
if [ -n "${UEFI:-}" ]; then
	cp /usr/share/OVMF/OVMF_VARS_4M.fd "$work/vars.fd"
	uefi=(-drive if=pflash,format=raw,readonly=on,file=/usr/share/OVMF/OVMF_CODE_4M.fd -drive "if=pflash,format=raw,file=$work/vars.fd")
fi
usb=()
if [ -n "${USB:-}" ]; then
	truncate -s "$USB" "$work/usb.raw"
	usb=(-device qemu-xhci -drive "if=none,id=stick,format=raw,cache=unsafe,file=$work/usb.raw" -device usb-storage,drive=stick,removable=on)
fi
boot=(-serial "file:$work/boot.log")
if [ -n "${DRIVER:-}" ]; then
	boot=(-chardev "socket,id=boot,path=$work/boot.sock,server=on,wait=off,logfile=$work/boot.log" -serial chardev:boot -monitor "unix:$work/monitor.sock,server=on,wait=off")
	python3 -I "$DRIVER" "$work/boot.sock" "$work/monitor.sock" >"$work/driver.log" 2>&1 &
fi
set +e
timeout "${TIMEOUT:-600}" qemu-system-x86_64 -M pc -accel "$accel" -cpu "$cpu" -smp 2 -m 1536 -nodefaults -no-user-config "${uefi[@]}" \
	-display none -vga std -global PIIX4_PM.disable_s3=0 -rtc base=utc \
	-drive "file=$work/disk.qcow2,if=virtio,cache=unsafe" -drive "file=$work/t.tar,if=virtio,format=raw,readonly=on" \
	-netdev user,id=n0,restrict=on -device virtio-net-pci,netdev=n0 \
	"${usb[@]}" "${boot[@]}" -serial "file:$work/out.log" ${QEMU_EXTRA:-}
rc=$?
set -e
[ -z "${KEEP:-}" ] || cp "$work/boot.log" "$KEEP"
cat "$work/out.log"
[ -z "${DRIVER:-}" ] || { cat "$work/driver.log"; ! grep -q FAIL "$work/driver.log"; }
[ $rc = 0 ] || { echo "the VM did not end by itself (rc $rc)"; tail -n 30 "$work/boot.log"; exit 1; }
[ "$(grep '^rc=' "$work/out.log" | tail -n 1 | tr -d '\r')" = rc=0 ]
