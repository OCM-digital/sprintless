# The image a development environment on the Sprintless server is made from:
# what a project that follows the contract needs to be fetched, set up and
# run. The tools a project pins are installed by its own `make setup`, with
# mise, into the developer's volume. The sprintless tool is not in the image:
# the server puts its own in the container when it starts it.
FROM debian:bookworm-slim

RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      ca-certificates curl git make bash less procps unzip xz-utils bzip2 gnupg openssh-client build-essential python3 \
 && rm -rf /var/lib/apt/lists/*

RUN curl -fsSL https://mise.run | MISE_INSTALL_PATH=/usr/local/bin/mise sh

RUN useradd --create-home --shell /bin/bash --uid 1000 dev
USER dev
WORKDIR /home/dev
ENV PATH=/home/dev/.local/share/mise/shims:/home/dev/.local/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
    MISE_YES=1 \
    LANG=C.UTF-8
