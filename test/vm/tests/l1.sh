# Reference machine l1 (test/vm/layouts.sh) is what it says it is.
. ./lib.sh
is "booted by GRUB from the disk" "$(cat /proc/cmdline)" "BOOT_IMAGE=/boot/vmlinuz-*"
is "root is ext4 of its own" "$(findmnt -no SOURCE,FSTYPE / | tr -s ' ')" "/dev/vda1 ext4"
is "/home is another file system" "$(findmnt -no SOURCE,FSTYPE /home | tr -s ' ')" "/dev/vda2 ext4"
is "/opt comes from /home" "$(findmnt -no SOURCE /opt)" "/dev/vda2\[/system/opt\]"
is "Flatpak's folder too" "$(findmnt -no SOURCE /var/lib/flatpak)" "/dev/vda2\[/system/flatpak\]"
is "Docker's data-root is in /home" "$(jq -r '."data-root"' /etc/docker/daemon.json)" "/home/system/docker"
used=$(df --output=pcent / | tail -n 1 | tr -dc 0-9)
[ "$used" -ge 90 ] && ok "root is nearly full ($used%)" || bad "root is only $used% full"
is "no unit failed" "$(systemctl --failed --no-legend --plain | awk '{print $1}' | tr '\n' ' ')" ""
finish
