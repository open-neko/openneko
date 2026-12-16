# Two images: "desktop" is the computer of one person, and "manager" starts
# one desktop container for each person.
#   docker build --target desktop -t openneko-computer-desktop recipes/computer
#   docker build --target manager -t openneko-computer recipes/computer
# The compiler libraries of the graphics stack go: the desktop draws in
# software on a virtual display and loads none of them.

FROM golang:1.26.10-bookworm AS build
WORKDIR /src
COPY go.mod *.go ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/openneko-computer .

FROM debian:bookworm-slim AS desktop
ARG TARGETARCH
ARG AGENT_DESKTOP_VERSION=1.4.1
ARG AGENT_DESKTOP_SHA256_ARM64=f249f9fe0ed4018eca51803b10d59a97daf9187c18c86d6b7d395b39f7dadc06
ARG AGENT_DESKTOP_SHA256_AMD64=c23fe4e4bcc59dc3775482a623c73c7984c62b2f8dd0ffdec0a92e6bebff6605
ENV DEBIAN_FRONTEND=noninteractive
RUN printf 'Acquire::Retries "5";\nAcquire::http::Timeout "30";\n' > /etc/apt/apt.conf.d/80-retries \
    && printf '%s\n' 'path-exclude=/usr/share/doc/*' 'path-include=/usr/share/doc/*/copyright' \
      'path-exclude=/usr/share/man/*' 'path-exclude=/usr/share/info/*' 'path-exclude=/usr/share/locale/*' > /etc/dpkg/dpkg.cfg.d/90-slim \
    && apt-get update && apt-get install -y --no-install-recommends \
      xvfb xauth openbox dbus dbus-daemon at-spi2-core libatk-bridge2.0-0 firefox-esr xdotool scrot x11-utils \
      fonts-dejavu-core fonts-noto-core python3-minimal python3-gi gir1.2-atspi-2.0 \
      nftables iproute2 procps util-linux findutils ca-certificates curl tini \
    && dpkg --compare-versions "$(dpkg-query -W -f='${Version}' ca-certificates)" ge 20250419~deb12u2 \
    && case "$TARGETARCH" in \
         arm64) arch=aarch64; sum=$AGENT_DESKTOP_SHA256_ARM64 ;; \
         amd64) arch=x86_64; sum=$AGENT_DESKTOP_SHA256_AMD64 ;; \
         *) echo "no agent-desktop build for $TARGETARCH" >&2; exit 1 ;; \
       esac \
    && file=agent-desktop-v${AGENT_DESKTOP_VERSION}-${arch}-unknown-linux-gnu.tar.gz \
    && curl -fsSLo /tmp/$file https://github.com/vercel-labs/agent-desktop/releases/download/v${AGENT_DESKTOP_VERSION}/$file \
    && echo "$sum  /tmp/$file" | sha256sum -c - \
    && tar -xzf /tmp/$file -C /usr/local/bin agent-desktop agent-desktop-linux-clipboard-owner \
    && apt-get purge -y curl && apt-get autoremove -y \
    && lib=/usr/lib/$(uname -m)-linux-gnu \
    && rm -rf $lib/libLLVM-*.so* $lib/libz3.so* $lib/dri $lib/libgs.so* /usr/share/poppler /usr/share/ghostscript \
      /usr/share/fonts/type1 /usr/share/fonts/X11 \
    && ldconfig \
    && find / -xdev -perm /6000 -type f -exec chmod a-s {} + \
    && rm -rf /var/lib/apt/lists/* /var/cache/debconf/*-old /var/log/* /tmp/*
COPY image/policies.json /usr/lib/firefox-esr/distribution/policies.json
COPY image/openbox-rc.xml /etc/openneko-computer/openbox-rc.xml
COPY image/desktop-session image/net-limit image/page-text /usr/local/bin/
RUN chmod 0755 /usr/local/bin/desktop-session /usr/local/bin/net-limit /usr/local/bin/page-text \
    && useradd -U -u 1000 -m -d /home/desktop -s /bin/bash desktop && chmod 0700 /home/desktop \
    && mkdir -p /run/user/1000 && chown desktop:desktop /run/user/1000
ENV HOME=/home/desktop USER=desktop LANG=C.UTF-8 PATH=/usr/local/bin:/usr/bin:/bin \
    DISPLAY=:1 XAUTHORITY=/run/user/1000/xauth XDG_RUNTIME_DIR=/run/user/1000 \
    DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus GNOME_ACCESSIBILITY=1 NO_AT_BRIDGE=0 MOZ_ENABLE_WAYLAND=0
USER desktop
WORKDIR /home/desktop
VOLUME /home/desktop
ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/desktop-session"]

FROM debian:bookworm-slim AS manager
COPY --from=docker:28-cli /usr/local/bin/docker /usr/local/bin/docker
COPY --from=build /out/openneko-computer /usr/local/bin/openneko-computer
ENV DOCKER_CONFIG=/tmp/docker
EXPOSE 8092
ENTRYPOINT ["/usr/local/bin/openneko-computer"]
