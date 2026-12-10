#!/bin/sh
# Installs the sprintless tool for this user, on Linux or a Mac, and connects
# it to the Sprintless server it was downloaded from. The tool does its work
# while it is open; it keeps itself up to date with the server.
set -eu

server="{{SERVER}}"
bin="$HOME/.local/bin"

case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) echo "sprintless runs on Linux and macOS, and this is $(uname -s)." >&2; exit 1 ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) echo "sprintless is made for x86_64 and arm64 machines, and this is $(uname -m)." >&2; exit 1 ;;
esac

# Projects are fetched with git and answer to make. On a Mac both come with
# Xcode's command line tools.
for tool in git make; do
  if ! command -v "$tool" >/dev/null 2>&1; then
    if [ "$os" = darwin ]; then
      echo "sprintless needs $tool. Install Xcode's command line tools with: xcode-select --install" >&2
    else
      echo "sprintless needs $tool. Install it with your package manager first." >&2
    fi
    exit 1
  fi
done
if ! command -v mise >/dev/null 2>&1; then
  echo "Projects pin their tools with mise, which is not installed. Get it from https://mise.jdx.dev before you work on one."
fi

mkdir -p "$bin"
echo "Downloading sprintless for $os-$arch from $server"
# Fetched with curl, the program is not marked as downloaded, so macOS runs
# it as it is, without it being signed by a developer.
if ! curl -fsSL "$server/download/sprintless?platform=$os-$arch" -o "$bin/sprintless.new"; then
  rm -f "$bin/sprintless.new"
  echo "The server has no sprintless for $os-$arch." >&2
  exit 1
fi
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

case ":$PATH:" in
  *":$bin:"*) ;;
  *)
    profile="$HOME/.profile"
    case "${SHELL:-}" in
      */zsh) profile="$HOME/.zshrc" ;;
      */bash) profile="$HOME/.bashrc" ;;
    esac
    echo "Add $bin to your PATH to run sprintless by name:"
    echo
    echo "  echo 'export PATH=\"\$HOME/.local/bin:\$PATH\"' >> $profile"
    echo
    ;;
esac
echo "Done. Run 'sprintless' to see your changes. It does its work while it is open."
