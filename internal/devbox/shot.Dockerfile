# The image a picture of a running website is taken with: a browser without
# a window, and letters to draw the page in.
FROM debian:bookworm-slim

RUN apt-get update \
 && apt-get install -y --no-install-recommends chromium fonts-liberation fonts-dejavu-core fonts-noto-color-emoji ca-certificates \
 && rm -rf /var/lib/apt/lists/*

RUN useradd --create-home --uid 1000 shot
USER shot
WORKDIR /home/shot
