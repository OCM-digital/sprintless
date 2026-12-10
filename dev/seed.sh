#!/usr/bin/env bash
# Fills the local Gitea with an organization, people, repositories and issues,
# and writes dev/.env, which tells the server to use it in place of GitHub.
# Run by `make up`. It does nothing when the Gitea is already filled.
set -euo pipefail
cd "$(dirname "$0")"

FORGE=http://127.0.0.1:7790
# Where the Sprintless server will be reached; Gitea sends people back to it.
SERVER=${SPRINTLESS_URL:-http://127.0.0.1:7700}
ORG=acme
# Everyone here has the same password. It only opens a Gitea on this machine.
PASSWORD=sprintless
BOT=sprintless
PEOPLE=(ada grace linus)

gitea() { docker compose exec -T gitea gitea "$@"; }

# What lets a development environment on the Sprintless server, which is a
# container, reach the Gitea, which is another: the network they share and
# the name the Gitea has on it.
DEV_ENVIRONMENTS="SPRINTLESS_DEV_NETWORK=sprintless-dev_default
SPRINTLESS_DEV_GIT=http://$BOT:$PASSWORD@gitea:3000/"

if [ -f .env ] && curl -fsS -o /dev/null -H "Authorization: Bearer $(sed -n 's/^SPRINTLESS_GITEA_TOKEN=//p' .env)" "$FORGE/api/v1/orgs/$ORG" 2>/dev/null; then
	# A file written before there were such environments gets what they need.
	grep -q '^SPRINTLESS_DEV_NETWORK=' .env || echo "$DEV_ENVIRONMENTS" >> .env
	exit 0
fi
echo "Filling the local Gitea on $FORGE"
# What the server remembered belongs to a Gitea that is gone.
rm -f sprintless-$ORG.json

# The server acts as the bot, the way it acts as its GitHub App on GitHub.
gitea admin user create --username "$BOT" --password "$PASSWORD" --email "$BOT@example.test" --admin --must-change-password=false >/dev/null 2>&1 || true
for person in "${PEOPLE[@]}"; do
	gitea admin user create --username "$person" --password "$PASSWORD" --email "$person@example.test" --must-change-password=false >/dev/null 2>&1 || true
done
TOKEN=$(gitea admin user generate-access-token --username "$BOT" --token-name "server-$(date +%s)" --scopes all --raw | tail -n 1)

answer=$(mktemp)
trap 'rm -f "$answer"' EXIT

# api METHOD path [json] makes one call and prints the answer. Something that
# is there already is fine, so the script can be run again after it was stopped.
api() {
	STATUS=$(curl -sS -o "$answer" -w '%{http_code}' -X "$1" "$FORGE/api/v1$2" \
		-H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' ${3:+-d "$3"})
	if [ "$STATUS" -ge 400 ] && [ "$STATUS" != 409 ] && [ "$STATUS" != 422 ]; then
		echo "$1 $2: $STATUS $(cat "$answer")" >&2
		exit 1
	fi
	cat "$answer"
}
field() { sed -n "s/.*\"$1\":\"\\([^\"]*\\)\".*/\\1/p"; }

# The organization belongs to the first person, so the bot is not one of its members.
api POST "/admin/users/${PEOPLE[0]}/orgs" "{\"username\":\"$ORG\",\"full_name\":\"Acme\",\"visibility\":\"private\"}" >/dev/null
api POST "/orgs/$ORG/teams" '{"name":"developers","permission":"write","includes_all_repositories":false,"units":["repo.code","repo.issues","repo.pulls"]}' >/dev/null
team=$(api GET "/orgs/$ORG/teams/search?q=developers" | sed -n 's/.*"data":\[{"id":\([0-9]*\).*/\1/p')
for person in "${PEOPLE[@]:1}"; do
	api PUT "/teams/$team/members/$person" >/dev/null
done

# repository NAME ABOUT FOLDER PERSON... makes a repository from the files in
# a folder and gives the people access to it.
repository() {
	local name=$1 about=$2 from=$3 work
	shift 3
	api POST "/orgs/$ORG/repos" "{\"name\":\"$name\",\"description\":\"$about\",\"private\":true,\"default_branch\":\"main\"}" >/dev/null
	# One that is there already keeps what it has, and gets no issues twice.
	FRESH=$([ "$STATUS" = 201 ] && echo yes || echo no)
	[ "$FRESH" = yes ] || return 0
	work=$(mktemp -d)
	cp -R "$from/." "$work"
	git -C "$work" init --quiet --initial-branch=main
	git -C "$work" add --all
	git -C "$work" -c user.name=Sprintless -c user.email="$BOT@example.test" -c commit.gpgsign=false commit --quiet --no-verify -m "Start of $name"
	git -C "$work" push --quiet --force "http://$BOT:$PASSWORD@${FORGE#http://}/$ORG/$name.git" main
	rm -rf "$work"
	for person in "$@"; do
		api PUT "/repos/$ORG/$name/collaborators/$person" '{"permission":"write"}' >/dev/null
	done
	# The labels a new repository has on GitHub; Gitea starts with none.
	for label in bug:d73a4a enhancement:a2eeef documentation:0075ca question:d876e3; do
		api POST "/repos/$ORG/$name/labels" "{\"name\":\"${label%%:*}\",\"color\":\"#${label##*:}\"}" >/dev/null
	done
}
issue() { # issue REPOSITORY TITLE [PERSON]
	[ "$FRESH" = yes ] || return 0
	api POST "/repos/$ORG/$1/issues" "{\"title\":\"$2\"${3:+,\"assignees\":[\"$3\"]}}" >/dev/null
}

repository webshop "The shop customers buy from" repos/project ada grace linus
issue webshop "Show delivery time on the product page" ada
issue webshop "Pay with MobilePay" grace
issue webshop "Remember the basket between visits"
issue webshop "Search finds products by colour" linus

repository customer-portal "Where customers see their orders and invoices" repos/project ada grace
issue customer-portal "Download an invoice as PDF" grace
issue customer-portal "Sign in with a one-time code"
issue customer-portal "Show the status of an order" ada

# Has no Makefile, so Sprintless tells what it lacks before it can be worked on.
repository legacy-api "The old order system, not yet on the project contract" repos/bare ada
issue legacy-api "Give the project a Makefile"

# What new projects are started from is not made here: the server puts the
# template it carries in the organization when it starts.

# People sign in to Sprintless through Gitea, as they do through the GitHub App.
app=$(api POST /user/applications/oauth2 "{\"name\":\"Sprintless $(date +%s)\",\"redirect_uris\":[\"$SERVER/auth/github/callback\"],\"confidential_client\":true}")

umask 077
cat > .env <<ENV
# Written by dev/seed.sh. The local Gitea stands in for GitHub.
SPRINTLESS_URL=$SERVER
SPRINTLESS_GITEA_URL=$FORGE
SPRINTLESS_GITEA_TOKEN=$TOKEN
SPRINTLESS_GITEA_CLIENT_ID=$(echo "$app" | field client_id)
SPRINTLESS_GITEA_CLIENT_SECRET=$(echo "$app" | field client_secret)
SPRINTLESS_GIT=http://$BOT:$PASSWORD@${FORGE#http://}/
$DEV_ENVIRONMENTS
ENV

echo "The organization $ORG has the people ${PEOPLE[*]} (password: $PASSWORD) and three repositories."
echo "See it on $FORGE, signed in as $BOT to see everything."
