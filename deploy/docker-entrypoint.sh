#!/bin/sh
set -e

# Fix data directory permissions when running as root.
# Docker named volumes / host bind-mounts may be owned by root,
# preventing the non-root sub2api user from writing files.
if [ "$(id -u)" = "0" ]; then
    mkdir -p /app/data
    # Use || true to avoid failure on read-only mounted files (e.g. config.yaml:ro)
    chown -R sub2api:sub2api /app/data 2>/dev/null || true
    # Some iproute2 builds check the inheritable bit before using file
    # capabilities. Only ip needs an effective capability, not the server.
    if [ -n "${NATIVE_IPV6_PREFIX:-}" ]; then
        if setpriv --inh-caps=+net_admin true 2>/dev/null; then
            exec setpriv --inh-caps=+net_admin su-exec sub2api "$0" "$@"
        fi
        echo "native IPv6 egress: container lacks NET_ADMIN, addresses cannot be assigned" >&2
    fi
    # Re-invoke this script as sub2api so the flag-detection below
    # also runs under the correct user.
    exec su-exec sub2api "$0" "$@"
fi

# Compatibility: if the first arg looks like a flag (e.g. --help),
# prepend the default binary so it behaves the same as the old
# ENTRYPOINT ["/app/sub2api"] style.
if [ "${1#-}" != "$1" ]; then
    set -- /app/sub2api "$@"
fi

exec "$@"
