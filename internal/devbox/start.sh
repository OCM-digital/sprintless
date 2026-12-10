# What a development environment runs when it starts: it tells git who the
# developer is and how the server lets it in to the repositories, connects
# the sprintless tool to the server, and leaves the rest to the tool.
set -e
git config --global user.name "$SPRINTLESS_USER"
git config --global user.email "$SPRINTLESS_USER@users.noreply.github.com"
git config --global init.defaultBranch main
git config --global credential.helper "/usr/local/bin/sprintless git-credential"
git config --global credential.useHttpPath true
mkdir -p "$HOME/projects"
sprintless connect -machine "$SPRINTLESS_MACHINE" -root "$HOME/projects" ${SPRINTLESS_AS:+-as "$SPRINTLESS_AS"} http://sprintless.internal
exec sprintless agent
