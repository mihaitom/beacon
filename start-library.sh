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
# locks the login to another server, which promises that one only. Printed,
# empty when nothing does.
library_held_back_by() {
    case "$(printf '%s' "$SERVER_LOCK" | tr '[:upper:]' '[:lower:]')" in
        1 | true | yes | on) echo "SERVER_LOCK=$SERVER_LOCK" ;;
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

# The user the library runs as, "uid:gid", from PUID and PGID (PGID
# defaults to PUID): what it writes into the music (tags, downloads, the
# trash folders) then belongs to whoever owns the music, and a file
# without write permission stays unwritten. Empty without either: root,
# as before. Fails on a value that is not a number, rather than writing as
# root after all.
library_user() {
    [ -z "$PUID" ] && [ -z "$PGID" ] && return 0
    gid="${PGID:-$PUID}"
    case "$PUID" in
        '' | *[!0-9]*) echo "PUID must be a user id (a number), not '${PUID}'" >&2; return 1 ;;
    esac
    case "$gid" in
        *[!0-9]*) echo "PGID must be a group id (a number), not '${gid}'" >&2; return 1 ;;
    esac
    echo "${PUID}:${gid}"
}

# Hands the library's own files in the data folder ($2) to its user ($1):
# the folder itself, where it makes library/, and everything named library*:
# that folder (database, key, backups, cover cache), and what lay beside it
# before and it moves in there (library/internal/datadir). Only what is not
# its yet, the cover cache holding thousands of files. Found by the shell's
# glob, not by find -path: the folder's name is then never a pattern, and a
# trailing slash in CONNECT_DATA_DIR changes nothing. A folder is walked
# through "$f/", which follows it when it links to another volume. The log
# folder goes to its group and keeps it for new files (setgid): connect,
# started with umask 002, rotates the log it shares with the library.
library_give_data() {
    user="$1" dir="$2"
    uid="${user%%:*}" gid="${user#*:}"
    mkdir -p "$dir/logs" || return 1
    chown "$user" "$dir" || return 1
    for f in "$dir"/library*; do
        [ -e "$f" ] || continue
        [ -d "$f" ] && f="$f/"
        find "$f" \( ! -user "$uid" -o ! -group "$gid" \) -exec chown -h "$user" {} + || return 1
    done
    chgrp "$gid" "$dir/logs" && chmod g+rwxs "$dir/logs" || return 1
    find "$dir/logs" -maxdepth 1 -name 'connect.log*' -exec chgrp "$gid" {} + -exec chmod g+rw {} + || return 1
}
