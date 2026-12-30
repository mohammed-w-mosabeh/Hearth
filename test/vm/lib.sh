# Shared by the tests in the VM (sourced).
fails=0
jq() { command jq -M "$@"; }
ok() { echo "ok    $*"; }
bad() { echo "FAIL  $*"; fails=$((fails + 1)); }
# is NAME GOT WANTED (a bash pattern)
is() { if [[ $2 == $3 ]]; then ok "$1"; else bad "$1: got '$2', want '$3'"; fi; }
finish() { [ "$fails" = 0 ] && echo "ALL OK"; exit "$((fails > 0))"; }
install_hearth() {
	dpkg -i ./*.deb >/tmp/dpkg.log 2>&1 || { cat /tmp/dpkg.log; bad "the package installs"; finish; }
	usermod -aG hearth owner
}
# call HELPER CMD [ARGS]: one command, as the user
call() { setpriv --reuid=owner --regid=owner --init-groups hearth-helperctl "$@" 2>&1; }
# codes: a probe's status and finding codes
codes() { jq -r '(.result // .) | .status + ": " + ([.evidence.findings[] | .code + (if .level == "fail" and .subject != "" then "(" + .subject + ")" else "" end)] | join(" "))' 2>/dev/null; }
