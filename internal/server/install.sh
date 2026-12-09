#!/bin/sh
# Installs the sprintless tool for this user, connects it to the Sprintless
# server it was downloaded from and starts its agent in the background.
set -eu

server="{{SERVER}}"
bin="$HOME/.local/bin"

if [ "$(uname -s)" != "Linux" ]; then
  echo "Sprintless runs on Linux only." >&2
  exit 1
fi
if [ "$(uname -m)" != "{{MACHINE}}" ]; then
  echo "This server only has sprintless for {{MACHINE}}, and this machine is $(uname -m)." >&2
  exit 1
fi

mkdir -p "$bin"
echo "Downloading sprintless from $server"
curl -fsSL "$server/download/sprintless" -o "$bin/sprintless.new"
chmod +x "$bin/sprintless.new"
mv "$bin/sprintless.new" "$bin/sprintless"

# The script itself arrives on standard input, so questions are asked on the terminal.
# On a server people sign in to, the website gives the line with a token in
# it, and the token says whose machine this is.
if [ -n "${SPRINTLESS_TOKEN:-}" ]; then
  "$bin/sprintless" connect -token "$SPRINTLESS_TOKEN" "$server"
elif [ -n "${SPRINTLESS_USER:-}" ]; then
  "$bin/sprintless" connect -as "$SPRINTLESS_USER" "$server"
else
  "$bin/sprintless" connect "$server" </dev/tty
fi
"$bin/sprintless" agent install || echo "The agent was not started in the background. Run 'sprintless agent' yourself, or keep 'sprintless' open."

case ":$PATH:" in
  *":$bin:"*) ;;
  *) echo "Add $bin to your PATH to run sprintless by name." ;;
esac
echo "Done. Run 'sprintless' to see your changes."
