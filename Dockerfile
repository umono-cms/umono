# The image of the Docker setup of Umono. It carries the CLI, not Umono:
# the binary of Umono is in the project directory, which docker-compose.yml
# mounts, so `umono upgrade` updates it as on a machine. The image is built
# on the machine that runs it and is published nowhere.
#
# Umono older than v0.11.0 does not run in this image: those releases need
# glibc, and Alpine has none.

# The digest is the base, the tag is for reading. It is the digest of the
# multi-platform index of the tag, so the image also builds on arm64.
FROM alpine:3.25@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e

# The base image is rebuilt only at the point releases of Alpine, the fixes
# go to the package repository of the branch: apk upgrade brings them, the
# list of root certificates among them.
#   ca-certificates: TLS of the contract activation and the update checks.
#   curl: downloads install.sh, which then uses it too.
#   minisign: install.sh verifies the signature of the CLI only with it.
#   su-exec: the entrypoint runs the commands as the owner of the project.
RUN apk upgrade --no-cache \
    && apk add --no-cache ca-certificates curl minisign su-exec

# The CLI is installed with the script and the release key that install it on
# a machine. minisign is installed, so the script always verifies the
# signature and installs nothing when it does not verify: the build prints
# "Signature verified: release cli@<tag>". The script installs into
# $HOME/.local/bin, which is moved to the PATH of the image.
RUN curl -fsSL --proto '=https' --tlsv1.2 https://umono.io/install.sh -o /tmp/install.sh \
    && HOME=/tmp/umono-cli PATH="/tmp/umono-cli/.local/bin:$PATH" sh /tmp/install.sh \
    && mv /tmp/umono-cli/.local/bin/umono /usr/local/bin/umono \
    && rm -rf /tmp/install.sh /tmp/umono-cli

COPY <<'EOF' /usr/local/bin/umono-docker
#!/bin/sh
# The entrypoint of the image. The directory of docker-compose.yml is mounted
# at /umono and the project is its subdirectory $UMONO_PROJECT.
#
#   create [flags]  umono create [flags] $UMONO_PROJECT, in /umono
#   serve           ./umono in the project: Umono itself
#   <command>       umono <command> in the project: upgrade, theme install
#
# Every command runs as the owner of /umono, so the files it writes belong to
# the owner of the directory on the host and not to root. Where the user of
# the host is root in the container (rootless Docker, Podman), /umono belongs
# to root and the command runs as root, which is that user.
set -eu

project="${UMONO_PROJECT:-site}"
owner=$(stat -c '%u:%g' /umono)

if [ "${1:-}" = create ]; then
    shift
    cd /umono
    exec su-exec "$owner" umono create "$@" "$project"
fi

if [ ! -d "/umono/$project" ]; then
    echo "error: there is no project in ./$project; create it first: docker compose run --rm cli create" >&2
    exit 1
fi
cd "/umono/$project"

if [ "${1:-}" = serve ]; then
    exec su-exec "$owner" ./umono
fi
exec su-exec "$owner" umono "$@"
EOF
RUN chmod 755 /usr/local/bin/umono-docker

WORKDIR /umono
ENTRYPOINT ["umono-docker"]
