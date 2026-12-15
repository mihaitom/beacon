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

# Beacon's own library: on when music is mounted at /music, unless the
# compose file locks the login to another server (start-library.sh).
. /start-library.sh
LIBRARY_ON=""
if music_mounted; then
    held_back_by=$(library_held_back_by)
    if [ -n "$held_back_by" ]; then
        echo "Music is mounted at /music, but ${held_back_by} is set:" \
            "the login is locked to another server, Beacon's own library does not start." >&2
    else
        LIBRARY_ON=1
    fi
fi

# 127.0.0.1 only, but Beacon runs on the host network, so another service on
# the host may hold 7072 already.
LIBRARY_PORT="${LIBRARY_PORT:-7072}"

if [ -n "$LIBRARY_ON" ]; then
    # Beacon signs in to it like to a Navidrome on this machine, as a fourth
    # kind of server on the login page: the other three stay open beside it.
    export BEACON_OWN_LIBRARY=1
    export BEACON_LIBRARY_URL="http://127.0.0.1:${LIBRARY_PORT}"
    # For the plays other apps report there, which the library hands to
    # connect's play history. Its own, since nginx adds the one above to
    # every request from outside.
    BEACON_LIBRARY_TOKEN="$(/app/.venv/bin/python -c 'import secrets; print(secrets.token_hex(32))')"
    export BEACON_LIBRARY_TOKEN
fi

# Persistent backend files (currently just paired AirPlay 2 credentials) land
# here by default — mount a volume at /data to keep them across container
# recreations/updates. No compose changes needed beyond that volume mount.
export CONNECT_DATA_DIR="${CONNECT_DATA_DIR:-/data}"

# The library writes into the music as PUID/PGID, the music's owner, when
# they are set (start-library.sh). A value that is not a number stops the
# container instead of writing as root after all.
LIBRARY_RUN=""
CONNECT_UMASK=""
if [ -n "$LIBRARY_ON" ]; then
    library_user=$(library_user) || exit 78
    if [ -n "$library_user" ]; then
        library_give_data "$library_user" "$CONNECT_DATA_DIR" || {
            echo "Could not hand ${CONNECT_DATA_DIR}'s library files to ${library_user}" >&2
            exit 78
        }
        LIBRARY_RUN="su-exec ${library_user}"
        CONNECT_UMASK=002
    fi
fi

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

# /rest/ goes to the library only while it runs, with the real client
# address from the proxies connect trusts.
mkdir -p /etc/nginx/library.d
rm -f /etc/nginx/library.d/rest.conf
if [ -n "$LIBRARY_ON" ]; then
    LIBRARY_REAL_IP_FROM=$(library_real_ip_from)
    export LIBRARY_PORT LIBRARY_REAL_IP_FROM
    envsubst '${LIBRARY_PORT} ${LIBRARY_REAL_IP_FROM}' \
        < /etc/nginx/templates/library.conf.template \
        > /etc/nginx/library.d/rest.conf
fi
# Prometheus metrics, only with a password: the library refuses them without,
# and counts wrong ones by the client's address, as for /rest/.
rm -f /etc/nginx/library.d/metrics.conf
if [ -n "$LIBRARY_ON" ] && [ -n "$LIBRARY_METRICS_PASSWORD" ]; then
    cat > /etc/nginx/library.d/metrics.conf <<EOF
location = /metrics {
  proxy_pass http://127.0.0.1:${LIBRARY_PORT}/metrics;
  proxy_set_header X-Connect-Token "";
${LIBRARY_REAL_IP_FROM}
  real_ip_header X-Forwarded-For;
  real_ip_recursive on;
  proxy_set_header X-Real-IP \$remote_addr;
}
EOF
fi

# settings.js is served via alias /etc/nginx/conf.d/settings.js (see ng.conf.template).
mkdir -p /etc/nginx/conf.d
envsubst \
    < /etc/nginx/templates/settings.js.template \
    > /etc/nginx/conf.d/settings.js

# Python backend
(cd /app && umask "${CONNECT_UMASK:-022}" && .venv/bin/python main.py) &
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
            $LIBRARY_RUN /usr/local/bin/beacon-library -listen "127.0.0.1:${LIBRARY_PORT}" \
                -connect "http://127.0.0.1:${PORT}" \
                -log-file "${CONNECT_DATA_DIR}/logs/connect.log" &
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
