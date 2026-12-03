# Headless Orca Host container with persistent Host State on /data.
FROM golang:1.27-bookworm AS helper-builder

WORKDIR /src/helper
COPY helper/go.mod ./
COPY helper/*.go ./
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /out/orca-host-helper .

FROM --platform=linux/amd64 debian:bookworm-slim

ARG ORCA_VERSION=1.4.287
ARG ORCA_SERVER_URL="https://github.com/stablyai/orca/releases/download/v${ORCA_VERSION}/orca-server-linux-x64.tar.gz"
ARG ORCA_SERVER_SHA256="a3a0240109ff4d968b5916eb83ae33b7bac2922179357e68fcfe3556b6ab1e15"

# Install runtime dependencies, build tools, Node.js, process reaper, Git, and GitHub CLI.
RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        build-essential \
        ca-certificates \
        curl \
        gh \
        git \
        libgcc-s1 \
        libstdc++6 \
        nodejs \
        npm \
        tini \
    && rm -rf /var/lib/apt/lists/*

# Install configurable agent CLIs globally.
ARG AGENT_CLI_PACKAGES="@anthropic-ai/claude-code"
RUN if [ -n "${AGENT_CLI_PACKAGES}" ]; then \
        npm install -g --no-audit --no-fund ${AGENT_CLI_PACKAGES} \
        && npm cache clean --force; \
    fi

# Install pinned headless Orca server archive and verify SHA256 checksum.
RUN curl -fsSL "${ORCA_SERVER_URL}" -o /tmp/orca-server.tar.gz \
    && echo "${ORCA_SERVER_SHA256}  /tmp/orca-server.tar.gz" | sha256sum -c - \
    && mkdir -p /opt/orca \
    && tar -xzf /tmp/orca-server.tar.gz -C /opt/orca --strip-components=1 \
    && rm -f /tmp/orca-server.tar.gz \
    && ln -sf /opt/orca/bin/orca-ide /usr/local/bin/orca-ide

# Map user home and Orca configuration into Host State while /tmp stays ephemeral.
ENV HOME=/data/home \
    XDG_CONFIG_HOME=/data/home/.config \
    TMPDIR=/tmp \
    PATH="/opt/orca/bin:${PATH}"

RUN mkdir -p /data /etc/profile.d \
    && chmod 1777 /tmp \
    && rm -f /etc/machine-id \
    && printf 'export HOME=/data/home\nexport XDG_CONFIG_HOME=/data/home/.config\nexport TMPDIR=/tmp\nexport PATH="/opt/orca/bin:${PATH}"\n[ -f /data/home/.config/orca-host/env ] && . /data/home/.config/orca-host/env\n' > /etc/profile.d/orca-host.sh \
    && chmod 0644 /etc/profile.d/orca-host.sh

COPY --from=helper-builder /out/orca-host-helper /usr/local/bin/orca-host-helper
COPY entrypoint.sh /usr/local/bin/orca-host-entrypoint
RUN chmod 0755 /usr/local/bin/orca-host-helper /usr/local/bin/orca-host-entrypoint

WORKDIR /data

ENTRYPOINT ["/usr/bin/tini", "-s", "--"]
CMD ["/usr/local/bin/orca-host-entrypoint"]
