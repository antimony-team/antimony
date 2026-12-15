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
# the nodes with scripts it runs in their network namespaces, or with Ansible,
# which reaches them through Docker, SSH or the network device libraries that
# netlab's own Ansible installer adds. netlab runs its host commands, like ip and
# tc, with sudo, also as root.
# Until a netlab release has netlab up --phase, netlab comes from the commit on
# dev that merged its pull request (ipspace/netlab#4313).
ARG NETLAB_PACKAGE="networklab @ https://github.com/ipspace/netlab/archive/6bc5f473ea426119d88fc2bf721e2f47daef9d76.tar.gz"
# The Ansible collections netlab needs for some devices that the Ansible package
# doesn't have, e.g. for SR Linux. They go next to the package's collections.
ARG ANSIBLE_COLLECTIONS="nokia.srlinux arubanetworks.aoscx dellemc.os10 ipinfusion.ocnos"
RUN apk add --no-cache python3 docker-cli openssh-client sshpass sudo iproute2 \
    && python3 -m venv /opt/netlab \
    && /opt/netlab/bin/pip install --no-cache-dir \
        "${NETLAB_PACKAGE}" "ansible<=11.10" \
        paramiko netmiko ncclient pynacl lxml \
        textfsm ttp jmespath ntc-templates \
    && /opt/netlab/bin/ansible-galaxy collection install \
        -p "$(/opt/netlab/bin/python -c 'import sysconfig; print(sysconfig.get_path("purelib"))')" \
        ${ANSIBLE_COLLECTIONS} \
    && rm -rf /root/.ansible
ENV PATH="/opt/netlab/bin:$PATH"

COPY --from=build /antimony-server .

EXPOSE 3000

ENTRYPOINT ["./antimony-server"]