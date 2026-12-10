# syntax=docker/dockerfile:1

# Alpine-based builder so the cgo parts (gopacket/afpacket) link statically
# against musl.
FROM golang:1.26-alpine AS build
WORKDIR /

# linux-headers provides linux/if_packet.h, which afpacket's cgo code includes.
RUN apk add --no-cache build-base linux-headers

RUN go env -w GOCACHE=/go-cache
RUN go env -w GOMODCACHE=/gomod-cache

COPY src/go.mod src/go.sum ./
RUN go mod download

COPY src .
# CGO is required: gopacket/afpacket defines pageSize via C.getpagesize().
RUN CGO_ENABLED=1 go build \
    -ldflags '-linkmode external -extldflags "-static"' \
    -o ./antimony-server

# The server deploys with containerlab's library, so the image needs no
# containerlab of its own. Alpine brings the CA certificates for OIDC and HTTPS.
FROM alpine:3.24
WORKDIR /app

# netlab generates and configures the labs of netlab topologies. It configures
# the nodes with Ansible, which reaches them through Docker, SSH or the network
# device libraries that netlab's own Ansible installer adds.
ARG NETLAB_VERSION=26.12
RUN apk add --no-cache python3 docker-cli openssh-client sshpass \
    && python3 -m venv /opt/netlab \
    && /opt/netlab/bin/pip install --no-cache-dir \
        "networklab==${NETLAB_VERSION}" "ansible<=11.10" \
        paramiko "netmiko[par4]" ncclient pynacl lxml \
        textfsm ttp jmespath ntc-templates
ENV PATH="/opt/netlab/bin:$PATH"

COPY --from=build /antimony-server .

EXPOSE 3000

ENTRYPOINT ["./antimony-server"]