FROM golang:1.27.4-bookworm AS build

RUN apt-get update && apt-get install -y --no-install-recommends \
    build-essential \
    pkg-config \
    libgl1-mesa-dev \
    xorg-dev \
    libwayland-dev \
    libxkbcommon-dev \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY gauge.go main.go monitoring.go ssh.go store.go terminal.go types.go ./
RUN CGO_ENABLED=1 go build -o /out/soomcast .

FROM debian:bookworm-slim

RUN apt-get update && apt-get install -y --no-install-recommends \
    libgl1 \
    libx11-6 \
    libxcursor1 \
    libxrandr2 \
    libxinerama1 \
    libxi6 \
    libxxf86vm1 \
    libwayland-client0 \
    libwayland-cursor0 \
    libwayland-egl1 \
    libxkbcommon0 \
    && rm -rf /var/lib/apt/lists/*

RUN mkdir -p /home/soomcast/.ssh && chmod 0755 /home/soomcast /home/soomcast/.ssh
WORKDIR /app
ENV HOME=/home/soomcast

COPY --from=build /out/soomcast /usr/local/bin/soomcast
ENTRYPOINT ["/usr/local/bin/soomcast"]
