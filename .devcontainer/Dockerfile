# Veritas — imagem de desenvolvimento e execução (Debian + Go + Chromium + poppler)
FROM golang:1.24-bookworm

RUN apt-get update \
 && apt-get install -y --no-install-recommends chromium poppler-utils ca-certificates fonts-dejavu-core fonts-liberation2 tzdata git \
 && (apt-get install -y --no-install-recommends fonts-inter fonts-jetbrains-mono || true) \
 && rm -rf /var/lib/apt/lists/*

ENV VERITAS_CHROME=/usr/bin/chromium \
    VERITAS_ADDR=0.0.0.0:8080 \
    TZ=Europe/Amsterdam \
    CGO_ENABLED=0

EXPOSE 8080
