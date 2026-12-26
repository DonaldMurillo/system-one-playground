# Linux desktop with SysOneScript, Studio and VS Code, for recording demos.
# Build from the repository root: tools/demo-box/demo-box build

FROM golang:1.27-bookworm AS gobuild
RUN apt-get update && apt-get install -y --no-install-recommends \
      libgtk-3-dev libwebkit2gtk-4.0-dev && rm -rf /var/lib/apt/lists/*
WORKDIR /src
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    mkdir -p /out && \
    go build -trimpath -buildvcs=false -o /out/sos ./cmd/sos && \
    go build -trimpath -buildvcs=false -o /out/sysone ./cmd/sysone && \
    go build -trimpath -buildvcs=false -o /out/sos-studio ./cmd/sos-studio && \
    cd desktop && \
    : "webkit2_40: without it Wails drops request headers and Studio gets 401s" && \
    go build -trimpath -buildvcs=false -tags desktop,production,webkit2_40 -ldflags "-s -w" \
      -o /out/sos-studio-desktop .

FROM node:22-bookworm-slim AS vsix
RUN npm install -g pnpm@9
WORKDIR /src/vscode
COPY LICENSE /src/LICENSE
COPY vscode/ ./
COPY --from=gobuild /out/sos ./bin/sos
# Not `pnpm package`: its prepackage step rebuilds the runtime copied in above.
RUN pnpm install --frozen-lockfile && \
    pnpm exec vsce package --no-dependencies --allow-unused-files-pattern -o /sysonescript.vsix

# Everything that changes with the repo. `demo-box update` sends only this.
FROM scratch AS payload
COPY --from=gobuild /out/ /usr/local/bin/
COPY tools/demo-box/box tools/demo-box/box-install tools/demo-box/entrypoint.sh /usr/local/bin/
COPY tools/demo-box/chromium-flags /etc/chromium.d/demo-box
COPY --from=vsix /sysonescript.vsix /opt/sysonescript.vsix
COPY examples/sos/ /opt/examples/
COPY tools/demo-box/update.Dockerfile /Dockerfile

FROM debian:bookworm-slim
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates curl git jq less procps sudo tini xz-utils \
      xvfb x11-utils x11-xserver-utils xdotool wmctrl xclip dbus-x11 \
      xfce4-panel xfce4-session xfce4-settings xfce4-terminal xfdesktop4 xfwm4 thunar \
      adwaita-icon-theme-full papirus-icon-theme arc-theme librsvg2-common \
      fonts-dejavu fonts-noto-core fonts-noto-color-emoji fonts-jetbrains-mono \
      libgtk-3-0 libwebkit2gtk-4.0-37 chromium ffmpeg x11vnc novnc websockify \
      evince libreoffice-calc libreoffice-impress libreoffice-gtk3 \
    && curl -fsSL -o /tmp/code.deb \
      "https://update.code.visualstudio.com/latest/linux-deb-$(dpkg --print-architecture | sed 's/amd64/x64/')/stable" \
    && apt-get install -y --no-install-recommends /tmp/code.deb \
    && rm -rf /tmp/code.deb /var/lib/apt/lists/*

# `sysone build` compiles with the Go toolchain.
COPY --from=gobuild /usr/local/go /usr/local/go
RUN useradd -m -s /bin/bash -G video demo && mkdir -p /recordings && chown demo:demo /recordings
ENV PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
    DISPLAY=:1 LANG=C.UTF-8 LIBGL_ALWAYS_SOFTWARE=1 WEBKIT_DISABLE_COMPOSITING_MODE=1
COPY --from=payload / /
RUN box-install
USER demo
WORKDIR /home/demo
ENTRYPOINT ["tini", "--", "entrypoint.sh"]
