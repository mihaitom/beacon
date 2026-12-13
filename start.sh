#!/bin/sh

# Defaults
export CONNECT_URL="${CONNECT_URL:-/api}"
# WEB_PORT is nginx's own listen port (the Beacon web UI); PORT is the
# Python backend's. Only need changing if the defaults are already taken on
# the host — e.g. running a second instance at the same time.
export WEB_PORT="${WEB_PORT:-7070}"
export PORT="${PORT:-7071}"

# The Connect API's token, fresh each start. Nothing outside this container
# needs it: nginx adds it to every request it proxies to the backend (see
# ng.conf.template), and own apps use a device key instead.
CONNECT_INTERNAL_TOKEN="$(/app/.venv/bin/python -c 'import secrets; print(secrets.token_hex(32))')"
export CONNECT_INTERNAL_TOKEN

# Beacon's own library (docs/plans/own-library.md, "Switched on by its
# mount"): on when music is mounted at /music or below it. A folder that is
# merely there does not count, so an image built on this one with a /music
# of its own does not switch it on. Field 5 of mountinfo is the mount point.
music_mounted() {
    awk '$5 == "/music" || index($5, "/music/") == 1 { found = 1 } END { exit !found }' \
        /proc/self/mountinfo 2>/dev/null
}

LIBRARY_ON=""
if music_mounted; then
    if [ -n "$NAVIDROME_INTERNAL_URL" ]; then
        # Set by hand: an instance that mounts /music for something else
        # keeps signing in where it always did.
        echo "Music is mounted at /music, but NAVIDROME_INTERNAL_URL is set:" \
            "Beacon's own library does not start, the login stays with ${NAVIDROME_INTERNAL_URL}." >&2
    else
        LIBRARY_ON=1
    fi
fi

# Fixed, as nothing about the library is set in the environment; it listens
# on 127.0.0.1 only, so it clashes only with a second instance on this host
# that has a library of its own.
LIBRARY_PORT=7072

if [ -n "$LIBRARY_ON" ]; then
    # Beacon signs in to it like to a Navidrome on this machine, and only to
    # it: an instance is a library or a client of another server, not both.
    export NAVIDROME_INTERNAL_URL="http://127.0.0.1:${LIBRARY_PORT}"
    export SERVER_LOCK=true
    export SERVER_TYPE=subsonic
    # Tells the login page there is no other server to name.
    export BEACON_OWN_LIBRARY=1
fi

# Persistent backend files (currently just paired AirPlay 2 credentials) land
# here by default — mount a volume at /data to keep them across container
# recreations/updates. No compose changes needed beyond that volume mount.
export CONNECT_DATA_DIR="${CONNECT_DATA_DIR:-/data}"

# Pairing with another Beacon is for desktop apps (connect/core/server_link.py).
export BEACON_HOSTED=1

# nginx access logging is off by default and only enabled with DEBUG=true,
# matching the Python backend's DEBUG-gated verbose logging.
case "$(printf '%s' "$DEBUG" | tr '[:upper:]' '[:lower:]')" in
    1 | true | yes | on) export NGINX_ACCESS_LOG="access_log /dev/stdout connect;" ;;
    *) export NGINX_ACCESS_LOG="access_log off;" ;;
esac

# Alpine nginx reads from /etc/nginx/http.d/, not conf.d/.
# Limit substitution to named vars only so nginx variables like $uri survive.
mkdir -p /etc/nginx/http.d
envsubst '${CONNECT_INTERNAL_TOKEN} ${NGINX_ACCESS_LOG} ${WEB_PORT} ${PORT}' \
    < /etc/nginx/templates/default.conf.template \
    > /etc/nginx/http.d/default.conf

# /rest/ goes to the library only while it runs. TRUSTED_PROXIES is
# connect's list (connect/core/trusted_proxies.py), loopback by default;
# only addresses and networks get into the config.
mkdir -p /etc/nginx/library.d
rm -f /etc/nginx/library.d/rest.conf
if [ -n "$LIBRARY_ON" ]; then
    LIBRARY_REAL_IP_FROM=$(printf '%s' "${TRUSTED_PROXIES:-127.0.0.1/32,::1/128}" |
        tr ',' '\n' | tr -d ' ' | grep -E '^[0-9A-Fa-f.:]+(/[0-9]+)?$' |
        sed 's/^/  set_real_ip_from /; s/$/;/')
    export LIBRARY_PORT LIBRARY_REAL_IP_FROM
    envsubst '${LIBRARY_PORT} ${LIBRARY_REAL_IP_FROM}' \
        < /etc/nginx/templates/library.conf.template \
        > /etc/nginx/library.d/rest.conf
fi

# settings.js is served via alias /etc/nginx/conf.d/settings.js (see ng.conf.template).
mkdir -p /etc/nginx/conf.d
envsubst \
    < /etc/nginx/templates/settings.js.template \
    > /etc/nginx/conf.d/settings.js

# Python backend
(cd /app && .venv/bin/python main.py) &
API_PID=$!

# The library restarts on its own when it crashes, instead of taking the
# container down: a file that crashes the scanner must not end every cast.
# The pause grows with repeated crashes and starts over after a run that
# lasted. On a configuration error (exit code 78), which a restart would
# only repeat, the loop ends, and with it the container (below): a Beacon
# whose login points at a library that is not there is broken, not healthy.
# With `restart: unless-stopped` Docker starts it again anyway, whatever the
# code (0 too), at growing intervals: it shows as restarting, with the
# library's error in the log each time, which is the point.
LIBRARY_PID=""
if [ -n "$LIBRARY_ON" ]; then
    (
        child=""
        trap '[ -n "$child" ] && kill "$child" 2>/dev/null; wait "$child"; exit 0' TERM INT
        pause=1
        while true; do
            started=$(date +%s)
            /usr/local/bin/beacon-library -listen "127.0.0.1:${LIBRARY_PORT}" &
            child=$!
            wait "$child"
            code=$?
            child=""
            if [ "$code" -eq 0 ] || [ "$code" -eq 78 ]; then
                exit "$code"
            fi
            if [ $(($(date +%s) - started)) -gt 300 ]; then
                pause=1
            fi
            echo "Library exited with code ${code}. Restarting in ${pause}s..." >&2
            # In the background, so a stop does not wait out the pause.
            sleep "$pause" &
            child=$!
            wait "$child"
            child=""
            pause=$((pause * 2))
            [ "$pause" -gt 300 ] && pause=300
        done
    ) &
    LIBRARY_PID=$!
fi

# nginx (keep in background so we can monitor both processes)
nginx -g "daemon off;" &
NGINX_PID=$!

# Stop every process and wait for it: the library may be writing its
# database, connect its state.
stop_all() {
    for pid in "$API_PID" "$NGINX_PID" "$LIBRARY_PID"; do
        [ -n "$pid" ] && kill "$pid" 2>/dev/null
    done
    for pid in "$API_PID" "$NGINX_PID" "$LIBRARY_PID"; do
        [ -n "$pid" ] && wait "$pid" 2>/dev/null
    done
}

# As PID 1, sh ignores the SIGTERM of `docker stop` unless it is trapped;
# everything would then be killed hard after the grace period.
trap 'stop_all; exit 0' TERM INT

# Whichever process exits first, stop the others and exit the container
# with that process's exit code, so `restart: unless-stopped` actually
# restarts on a crash of any one. The library counts only once its restart
# loop has given up.
while true; do
    for name in backend nginx library; do
        case "$name" in
            backend) pid=$API_PID ;;
            nginx) pid=$NGINX_PID ;;
            library) pid=$LIBRARY_PID ;;
        esac
        [ -z "$pid" ] && continue
        if ! kill -0 "$pid" 2>/dev/null; then
            wait "$pid"
            EXIT_CODE=$?
            echo "${name} exited with code ${EXIT_CODE}. Stopping the rest..."
            stop_all
            exit "$EXIT_CODE"
        fi
    done
    sleep 1
done
