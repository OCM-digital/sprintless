#!/bin/bash
# What an expansion machine of Sprintless runs once, as root, when it first
# starts: it installs what a project needs to be fetched, set up and run
# (git, make, mise and Docker), and the sprintless tool, which dials the
# Sprintless server and does the rest. Nothing on the machine listens for
# connections.
#
# What it does is written to /var/log/sprintless-setup.log.
set -euo pipefail
exec >/var/log/sprintless-setup.log 2>&1

server={{SERVER}}
machine={{MACHINE}}
person={{PERSON}}

export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y --no-install-recommends \
  ca-certificates curl git make bash less procps unzip xz-utils bzip2 gnupg openssh-client build-essential python3 \
  docker.io docker-compose-v2 docker-buildx
curl -fsSL https://mise.run | MISE_INSTALL_PATH=/usr/local/bin/mise sh

# The developer's work is done as a user of its own, which may use Docker.
id dev >/dev/null 2>&1 || useradd --create-home --shell /bin/bash dev
usermod --append --groups docker dev

# The tool is the developer's own file, so it can keep itself up to date
# with the server.
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
esac
install --directory --owner dev --group dev /home/dev/.local /home/dev/.local/bin /home/dev/projects
curl -fsSL "$server/download/sprintless?platform=linux-$arch" -o /home/dev/.local/bin/sprintless
chown dev:dev /home/dev/.local/bin/sprintless
chmod 755 /home/dev/.local/bin/sprintless

# Who the machine is to the server. Only root reads the file; the service
# below is given what is in it.
install --directory --mode 700 /etc/sprintless
cat >/etc/sprintless/machine.env <<ENV
SPRINTLESS_SERVER=$server
SPRINTLESS_MACHINE=$machine
SPRINTLESS_USER=$person
SPRINTLESS_TOKEN={{TOKEN}}
SPRINTLESS_AS={{AS}}
SPRINTLESS_EXPANSION={{PROJECT}}
SPRINTLESS_GIT_FROM={{GIT}}
MISE_YES=1
LANG=C.UTF-8
PATH=/home/dev/.local/share/mise/shims:/home/dev/.local/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
ENV
chmod 600 /etc/sprintless/machine.env

# What the service runs: it tells git who the developer is and how the
# server lets it in to the repository, connects the tool to the server, and
# leaves the rest to the tool.
cat >/usr/local/bin/sprintless-machine <<'RUN'
#!/bin/sh
set -e
git config --global user.name "$SPRINTLESS_USER"
git config --global user.email "$SPRINTLESS_USER@users.noreply.github.com"
git config --global init.defaultBranch main
git config --global credential.helper "$HOME/.local/bin/sprintless git-credential"
git config --global credential.useHttpPath true
sprintless connect -machine "$SPRINTLESS_MACHINE" -root "$HOME/projects" ${SPRINTLESS_AS:+-as "$SPRINTLESS_AS"} "$SPRINTLESS_SERVER"
exec sprintless agent
RUN
chmod 755 /usr/local/bin/sprintless-machine

cat >/etc/systemd/system/sprintless.service <<'UNIT'
[Unit]
Description=The sprintless tool, which works for the Sprintless server
After=network-online.target docker.service
Wants=network-online.target

[Service]
User=dev
WorkingDirectory=/home/dev
EnvironmentFile=/etc/sprintless/machine.env
ExecStart=/usr/local/bin/sprintless-machine
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
UNIT
systemctl daemon-reload
systemctl enable --now docker sprintless
echo "The machine is set up"
