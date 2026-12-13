# Sourced by start.sh: the decisions about Beacon's own library
# (docs/plans/own-library.md, "Switched on by its mount"), kept apart so
# connect/tests/test_start_library.py can run them without a container.

# Music mounted at /music or below it. A folder that is merely there does
# not count, so an image built on this one with a /music of its own does not
# switch it on. Field 5 of mountinfo is the mount point.
music_mounted() {
    awk '$5 == "/music" || index($5, "/music/") == 1 { found = 1 } END { exit !found }' \
        "${1:-/proc/self/mountinfo}" 2>/dev/null
}

# Why the library stays off although music is mounted: the compose file
# names a server to sign in to, or says the login is free. Printed, empty
# when nothing does.
library_held_back_by() {
    for name in SERVER_URL NAVIDROME_INTERNAL_URL JELLYFIN_INTERNAL_URL; do
        eval "value=\${$name}"
        if [ -n "$value" ]; then
            echo "$name"
            return
        fi
    done
    case "$(printf '%s' "$SERVER_LOCK" | tr '[:upper:]' '[:lower:]')" in
        0 | false | no | off) echo "SERVER_LOCK=$SERVER_LOCK" ;;
    esac
}

# nginx's set_real_ip_from lines for TRUSTED_PROXIES, connect's list
# (connect/core/trusted_proxies.py), loopback by default. Only addresses and
# networks get into the config; a host name or anything else is left out.
library_real_ip_from() {
    printf '%s' "${TRUSTED_PROXIES:-127.0.0.1/32,::1/128}" |
        tr ',' '\n' | tr -d ' ' | grep -E '^[0-9A-Fa-f.:]+(/[0-9]+)?$' |
        sed 's/^/  set_real_ip_from /; s/$/;/'
}
