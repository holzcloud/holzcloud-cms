# SPDX-FileCopyrightText: 2026 holzcloud.ch
# SPDX-License-Identifier: AGPL-3.0-only
# An image for the cluster. Two stages, and the second one is nearly empty.
#
# The program is a single binary without CGO: templates, assets, migrations and
# fonts sit inside it through embed.FS. So the runtime stage needs no
# distribution, no libraries and no package manager — only the root
# certificates for sending mail and a user that is not root. distroless/static
# brings both.
#
# It is built for linux/amd64, like the rest of the project since 1.4.
#
# Both base images are named by digest as well as by tag: the tag says what it
# is, the digest says which bytes, so a tag moved upstream cannot change the
# build unnoticed. Dependabot (the docker entry in .github/dependabot.yml)
# proposes the new digest as a pull request.

FROM golang:1.26.11@sha256:dd1390438221f8eeb6ac8d2c298a22a55a7212a09d2e66bee100f6103e036d62 AS build

WORKDIR /src

# The module list first, then the source: that way the layer with the
# dependencies stays in the cache as long as go.mod and go.sum do not change.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# The same particulars the release workflow writes into the binary. Without
# them `holzcloud version` reports "dev", and the admin shows a version in its
# footer that nobody can tie to a release — which is exactly the statement
# AGPL §13 asks for.
ARG VERSION=dev
ARG COMMIT=unknown

RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
    -ldflags="-s -w -X main.Version=${VERSION} -X main.Commit=${COMMIT}" \
    -o /holzcloud ./cmd/holzcloud

RUN mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab

COPY --from=build /holzcloud /holzcloud

# The binary prints the licences of everything it links and the licence of its
# name and mark (`holzcloud licenses`). The program's own licence, NOTICE
# (copyright holder, contact, additional terms) and that brand licence lie
# beside it as files too, because the image is all that its recipient gets.
# The Debian texts of the base image are already in it, under /usr/share/doc
# and /usr/share/common-licenses (cmd/holzcloud/assets/VENDOR.md).
COPY LICENSE NOTICE /
COPY LICENSES/LicenseRef-holzcloud-Brand.txt /LICENSES/LicenseRef-holzcloud-Brand.txt

# An empty /data that belongs to nonroot. Docker fills a fresh named volume
# from the image's directory, owner included, so `docker run -v holzcloud:/data`
# hands the process a directory it can write. Without it the volume belonged to
# root and the first start ended with "unable to open database file".
COPY --from=build --chown=65532:65532 /out/data /data

# The data directory is mounted at run time and deliberately not declared as a
# VOLUME here: a VOLUME with no mount point silently creates a nameless volume
# on every start, and the SQLite file inside it would be gone at the next start
# without anything anywhere having failed.
#
# HOLZCLOUD_LISTEN=0.0.0.0, because since 1.10 the service binds only 127.0.0.1
# by default. That is right for the setup with Caddy on the same machine and
# wrong in a container without exception: the container is its own network
# space, and a published port, a Kubernetes service and the kubelet's probes
# all arrive over the container's address — on the loopback they would find
# nobody. The container started, reported nothing and answered no request. Held
# by cmd/holzcloud/dockerfile_test.go.
ENV HOLZCLOUD_DATA_DIR=/data \
    HOLZCLOUD_PORT=8080 \
    HOLZCLOUD_LISTEN=0.0.0.0

EXPOSE 8080

# 65532, the user from distroless. The mounted directory has to belong to them
# — in the cluster through fsGroup.
USER nonroot:nonroot

ENTRYPOINT ["/holzcloud"]
CMD ["serve"]
