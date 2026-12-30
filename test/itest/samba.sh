# shellcheck shell=bash
# Read by check.sh, whose helpers it uses.
# Shared folders (docs/specs/plus.md C6, R12) with Debian's Samba: the steps of
# the setup, a share made through Hearth, and a client on another network that
# opens it with the password, is refused without it, and is kept out by the
# firewall until the page opens it.
echo "== shared folders (R12)"
fsays() { # fsays "description" jq-filter json
	if jq -e "$2" >/dev/null 2>&1 <<<"$3"; then pass "$1"; else fail "$1: ${3:0:1500}"; fi
}
sact() { # sact KIND ACTION TARGET PARAMS -- as the page does it: a preview, then its token
	local body tok
	body=$(jq -nc --arg t "$3" --argjson p "$4" '{target:$t,params:$p}')
	tok=$(post "actions/$1/$2" "$(jq -c '. + {preview:true}' <<<"$body")")
	jq -e .token >/dev/null 2>&1 <<<"$tok" || { echo "$tok"; return; }
	post "actions/$1/$2" "$(jq -c --argjson k "$(jq .token <<<"$tok")" '. + {token:$k}' <<<"$body")"
}
back() { # a new login of the user, and hearthd with it
	systemctl restart user@$uid.service
	wait_until 30 systemctl is-active user@$uid.service || fail "user manager restarted"
	asuser systemctl --user start hearthd.service || true
	wait_until 15 curl -fsS "http://127.0.0.1:$port/api/v1/health" || fail "hearthd back"
	key=$(api_key)
}
key=$(api_key)
home=/home/tester
smbpass='Itest pass " $(id) 9'

fsays "without Samba the page says so" '.installed == false and .shares == []' "$(pkgs_api samba)"
apt-get install -y -qq --no-install-recommends /opt/samba-debs/*.deb >/tmp/samba-apt.log 2>&1 || { fail "the real samba is installed"; tail -5 /tmp/samba-apt.log; }
sed -i '/^\[global\]/a map to guest = Bad User' /etc/samba/smb.conf
cat >>/etc/samba/smb.conf <<'CONF'
[Common <img src=x>]
path = /srv/gone
guest ok = yes
CONF
usermod -aG hearth "$user"
systemctl restart smbd || true
check "smbd runs" wait_until 20 systemctl is-active smbd
back
v=$(pkgs_api samba)
fsays "it is read: running, no SMB1, guests" '.running and .conf.smb1 == false and .conf.guests and .broker == "" and .me.user == "tester" and (.me.member or .me.password | not)' "$v"
fsays "a share of smb.conf is shown with what is wrong with it" '[.shares[] | select(.from == "conf" and (.name | startswith("Common")))][0] | .problem == "gone" and .guest and (.mine | not)' "$v"
sum=$(sha256sum /etc/samba/smb.conf /etc/shadow)
mkdir -p $home/Itest $home/Keys/deep $home/.hidden
echo "from the share" >$home/Itest/hello.txt; echo x >$home/Keys/deep/work.kdbx
chown -R tester: $home/Itest $home/Keys $home/.hidden
usershares() { ls /var/lib/samba/usershares; }

echo "-- the steps"
fsays "no share before the group" '.error == "no_group"' "$(sact samba share Itest '{"path":"/home/tester/Itest","write":"no"}')"
fsays "joining asks polkit" '.error == "unauthorized"' "$(sact samba join sambashare '{}')"
check "the account is not in the group" not grep -q "^sambashare:.*tester" /etc/group
fsays "a password asks polkit" '.error == "unauthorized"' "$(post samba/password "$(jq -nc --arg p "$smbpass" '{password:$p}')")"
echo 'polkit.addRule(function(a, s) { if ((a.id.indexOf("org.hearth.samba.") == 0 || a.id == "org.hearth.firewall.manage") && s.user == "tester") return polkit.Result.YES; });' >/etc/polkit-1/rules.d/58-hearth-itest-samba.rules
sleep 1
fsays "the group is joined" '.done == 1' "$(sact samba join sambashare '{}')"
check "in the system's list" grep -q "^sambashare:.*tester" /etc/group
check "its other groups stay" grep -q "^hearth:.*tester" /etc/group
check "gshadow keeps its owner and mode" test "$(stat -c '%U:%G %a' /etc/gshadow)" = "root:shadow 640"
fsays "a new login is still needed" '.me.member and (.me.active | not)' "$(pkgs_api samba)"
back
fsays "after it the group counts" '.me.active' "$(pkgs_api samba)"
fsays "no share before the password" '.error == "no_password"' "$(sact samba share Itest '{"path":"/home/tester/Itest","write":"no"}')"
fsays "a short password is refused" '.error == "password_form"' "$(post samba/password '{"password":"short"}')"
fsays "the password is set" '.ok' "$(post samba/password "$(jq -nc --arg p "$smbpass" '{password:$p}')")"
fsays "and is known to be" '.me.password and .accounts == ["tester"]' "$(pkgs_api samba)"
check "neither the system's password nor smb.conf changed" test "$(sha256sum /etc/samba/smb.conf /etc/shadow)" = "$sum"
check "the password is in no log of the system" not grep -qF 'Itest pass' <<<"$(journalctl --no-pager -o cat)"
check "nor in anything Hearth stored" not grep -rqF 'Itest pass' $home/.local/share/hearth $home/.config/hearth /var/log/hearth /var/lib/hearth
check "the log has the call without it" grep -q 'samba.set_password' <<<"$(journalctl -u hearth-broker --no-pager -o cat)"

echo "-- never shared"
refused() { # refused CODE PATH
	fsays "refused: $2 ($1)" '.error | split("|")[0] == "'"$1"'"' "$(sact samba share Bad "$(jq -nc --arg p "$2" '{path:$p,write:"no"}')")"
}
ln -sfn $home $home/Itest-link; ln -sfn /etc $home/Etc-link; mkdir -p /srv/theirs
for x in home:$home home:/home system:/ system:/etc dot:$home/.hidden keys:$home/Keys home:$home/Itest-link system:$home/Etc-link gone:$home/nothing path:$home/../tester/Itest not_mine:/srv/theirs; do refused "${x%%:*}" "${x#*:}"; done
unlink /home/tester/Itest-link; unlink /home/tester/Etc-link
check "nothing was shared" test -z "$(usershares)"

echo "-- a share"
fsays "a folder is shared" '.done == 1' "$(sact samba share Itest '{"path":"/home/tester/Itest","write":"yes","comment":"<img src=x>"}')"
fsays "a name is taken once" '.error == "exists"' "$(sact samba share itest '{"path":"/home/tester/Itest","write":"no"}')"
check "guests are off in Samba's own file: $(tr '\n' ' ' </var/lib/samba/usershares/itest)" grep -q '^guest_ok=n' /var/lib/samba/usershares/itest
fsays "it is listed as mine, for me alone" '[.shares[] | select(.from == "user")] | length == 1 and .[0].mine and .[0].guest == false and .[0].who == [{"name":"tester","mode":"full"}]' "$(pkgs_api samba)"
fsays "the page's test connects, and not without a password" '.ok and .closed' "$(post samba/test "$(jq -nc --arg p "$smbpass" '{share:"Itest",password:$p}')")"
fsays "a wrong password is told" '(.ok | not) and .code == "password" and .closed' "$(post samba/test '{"share":"Itest","password":"wrong pass"}')"

# Another device: a network of its own, reached through a cable.
ip netns add lan; ip link add dev itlan type veth peer name itdev; ip link set itdev netns lan
ip addr add 192.168.77.1/24 dev itlan; ip link set itlan up
ip -n lan addr add 192.168.77.2/24 dev itdev; ip -n lan link set itdev up; ip -n lan link set lo up
printf 'username = tester\npassword = %s\n' "$smbpass" >/run/itest-smb; chmod 600 /run/itest-smb
device() { ip netns exec lan timeout 25 smbclient //192.168.77.1/Itest "$@"; }
check "another device opens it with the password" grep -q 'from the share' <<<"$(device -A /run/itest-smb -E -c 'get hello.txt -' 2>/dev/null)"
check "and writes" device -A /run/itest-smb -c 'put /etc/hostname sent.txt'
check "the file belongs to me" test "$(stat -c %U $home/Itest/sent.txt)" = tester
check "without a password it is refused" not device -N -c ls
check "with a wrong one too" not device -U 'tester%wrong' -c ls
check "and with a name nobody has" not device -U 'nobody-here%x' -c ls
check "the old protocol is refused" not device -A /run/itest-smb --option='client min protocol=NT1' -m NT1 -c ls
sleep 20 | ip netns exec lan smbclient //192.168.77.1/Itest -A /run/itest-smb >/dev/null 2>&1 & hold=$!
sleep 2
fsays "who is connected is shown" '[.sessions[] | select(.user == "tester" and (.shares | index("Itest")))] | length >= 1' "$(pkgs_api samba)"
wait $hold || true

echo "-- the firewall"
ufw --force enable >/dev/null
fsays "it is known to be closed" '.firewall.on and (.firewall.open | not)' "$(pkgs_api samba)"
check "the other device is kept out" not device -A /run/itest-smb -c ls
fsays "opening it is an action of its own, for one network" '.done == 1' "$(sact firewall rule-add ufw '{"action":"allow","proto":"tcp","port":"445","source":"192.168.77.0/24"}')"
fsays "it is shown" '.firewall.from == ["192.168.77.0/24"] and (.firewall.wide | not)' "$(pkgs_api samba)"
check "the other device gets in again" device -A /run/itest-smb -c ls
ufw --force disable >/dev/null 2>&1

echo "-- a tile, and the end"
fsays "the Launcher takes the share's address" '.id > 0' "$(post launcher/services '{"name":"Itest","url":"smb://192.168.77.1/Itest","health_check":true,"check_port":445}')"
# Without a page open and without an alert no service is asked, so ask here.
fsays "and sees that it answers" '[.. | objects | select(.state? == "up")] | length >= 1' "$(post launcher/look '{"address":"smb://192.168.77.1/Itest"}')"
mv $home/Itest $home/Itest2
fsays "a folder that is gone is told" '[.shares[] | select(.name == "Itest" or .name == "itest")][0].problem == "gone"' "$(pkgs_api samba)"
mv $home/Itest2 $home/Itest
fsays "a share of smb.conf cannot be stopped here" '.error == "no_share"' "$(sact samba unshare Common '{}')"
mine=$(pkgs_api samba | jq -r '[.shares[] | select(.mine)][0].name')
fsays "sharing stops" '.done == 1' "$(sact samba unshare "$mine" '{}')"
check "it is gone from Samba" test -z "$(usershares)"
check "the folder stays" test -f $home/Itest/hello.txt
check "the other device finds nothing" not device -A /run/itest-smb -c ls
for u in 'hearth-samba@*' 'hearth-sambashare@*'; do check "no $u failed or is left" test -z "$(systemctl list-units --all --no-legend --plain "$u" | grep -v inactive)"; done
ip netns del lan
rm -f /etc/polkit-1/rules.d/58-hearth-itest-samba.rules /run/itest-smb
