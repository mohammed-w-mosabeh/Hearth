#!/bin/sh
# Runs inside the throwaway Docker-in-Docker container of run.sh: starts a
# Docker of its own, makes one of everything, and runs the test on it.
# Nothing is pulled.
set -eu
dockerd >/tmp/dockerd.log 2>&1 &
i=0
until docker info >/dev/null 2>&1; do
	i=$((i + 1))
	[ "$i" -lt 60 ] || { tail -20 /tmp/dockerd.log; exit 1; }
	sleep 0.5
done
mib() { dd if=/dev/urandom of="$2" bs=1M count="$1" 2>/dev/null; }

mkdir -p /root-of-base /build
cp -a /bin /lib /root-of-base/
tar -C /root-of-base -c bin lib | docker import - base:1 >/dev/null
printf 'FROM base:1\nCOPY blob /blob\nRUN cat /blob >/copy\n' >/build/Dockerfile

# The cache of a build whose image is kept is shared with the image, and
# stays. So two builds leave only cache, and two more make the images.
mib 5 /build/blob
docker build -q --output type=cacheonly /build >/dev/null
sleep 2
BETWEEN_BUILDS=$(date +%s)
export BETWEEN_BUILDS
sleep 2
mib 3 /build/blob
docker build -q --output type=cacheonly /build >/dev/null
for i in needed spare; do
	mib 4 /build/blob
	docker build -q -t "$i:1" /build >/dev/null
done

docker run --name stopped needed:1 true
docker volume create pgdata >/dev/null
docker volume create --label org.hearth.stack=notes notes_photo >/dev/null
docker run --rm -v pgdata:/d base:1 dd if=/dev/urandom of=/d/x bs=1M count=2 2>/dev/null
# "rm" without -v leaves the container's anonymous volume behind.
docker run --name left -v /d base:1 dd if=/dev/urandom of=/d/x bs=1M count=1 2>/dev/null
docker rm left >/dev/null
docker run -d --name loud base:1 sh -c 'busybox yes abcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwxyz | busybox head -c 30000000; sleep 600' >/dev/null
i=0
until [ "$(du -m /var/lib/docker/containers/*/*-json.log | awk '{n += $1} END {print n}')" -ge 55 ]; do
	i=$((i + 1))
	[ "$i" -lt 60 ] || { echo "the log did not grow"; exit 1; }
	sleep 0.5
done
/t/fusha.test -test.run '^TestRealDocker$' -test.v

# The Launcher (docs/specs/plus.md, R4): with and without labels, a database,
# one its owner hides, and a dashboard with its folder.
mkdir -p /web /dash
cat >/web/answer.sh <<'EOF'
#!/bin/sh
printf 'HTTP/1.0 200 OK\r\nContent-Type: text/html\r\n\r\n<title>A plain page</title>'
EOF
chmod 0755 /web/answer.sh
for i in postgres:16 ghcr.io/gethomepage/homepage:v1; do docker tag base:1 "$i"; done
web() { # name image options...
	n=$1 i=$2
	shift 2
	docker run -d --name "$n" -v /web:/web:ro "$@" "$i" busybox nc -lk -p 80 -e /web/answer.sh >/dev/null
}
web shows base:1 -p 8989:80 -l homepage.name="My shows" -l homepage.group=Media -l homepage.href=http://shows.lan:8989/ \
	-l homepage.widget.key=SECRETVALUE -l com.docker.compose.project=tv
web plain base:1 -p 8088:80
web db postgres:16 -p 5432:80
web hidden base:1 -p 8090:80 -l hearth.hide=true
web dash ghcr.io/gethomepage/homepage:v1 -v /dash:/app/config
printf -- '- Media:\n    - Films:\n        href: http://10.1.2.3:7878/\n        widget: {type: radarr, url: "http://10.1.2.3:7878", key: SECRETVALUE}\n' >/dash/services.yaml
rm -f /tmp/go-on
(until [ -e /tmp/go-on ]; do sleep 0.2; done; web later base:1 -p 8091:80) &
exec /t/launcher.test -test.run '^TestRealDocker$' -test.v
