FROM golang:1.26-bookworm AS go

# Ubuntu 24.04 with native Chromium and dependencies for amd64 and arm64.
FROM mcr.microsoft.com/playwright:v1.66.0-noble
COPY --from=go /usr/local/go /usr/local/go
ENV GOPATH=/home/pwuser/go \
    GOCACHE=/home/pwuser/.cache/go-build \
    PATH=/usr/local/go/bin:/home/pwuser/go/bin:$PATH

RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    build-essential ca-certificates curl git mesa-vulkan-drivers pkg-config xauth xvfb \
    dbus-x11 novnc openssl tigervnc-standalone-server websockify xfce4 xfce4-terminal x11-utils \
    && rm -rf /var/lib/apt/lists/*

# chromedp discovers Chromium by executable name on PATH.
RUN set -eu; \
    browser="$(find /ms-playwright/chromium-* -type f -name chrome -print -quit)"; \
    test -x "$browser"; \
    ln -s "$browser" /usr/local/bin/chromium; \
    install -d -o pwuser -g pwuser "$GOPATH" /home/pwuser/.cache "$GOCACHE" /workspaces/brocli

COPY --chmod=755 .devcontainer/desktop.sh /usr/local/bin/brocli-desktop
RUN install -d -m 1777 /tmp/.X11-unix && \
    ln -sf vnc.html /usr/share/novnc/index.html && \
    printf '%s\n' '[Desktop Entry]' 'Type=Application' 'Name=Chromium' \
    'Exec=/usr/local/bin/chromium' 'Categories=Network;WebBrowser;' \
    > /usr/share/applications/brocli-chromium.desktop

ENV HOME=/home/pwuser DISPLAY=:1 XDG_RUNTIME_DIR=/home/pwuser/.runtime XAUTHORITY=/home/pwuser/.Xauthority
USER pwuser
WORKDIR /workspaces/brocli
RUN go version && chromium --version
CMD ["/usr/local/bin/brocli-desktop"]
