package link

// What the server tells the sprintless tool in the container of a preview:
// a change that is shown running on the Sprintless server. It is told in
// the environment.
const (
	// The folder the change is checked out in.
	PreviewDirEnv = "SPRINTLESS_PREVIEW_DIR"
	// What this start of the container is called. The code is fetched for
	// one start, and the website waits for the code of its own.
	PreviewStartEnv = "SPRINTLESS_PREVIEW_START"
	// Where the code is fetched from, and the branch.
	PreviewRemoteEnv = "SPRINTLESS_PREVIEW_REMOTE"
	PreviewBranchEnv = "SPRINTLESS_PREVIEW_BRANCH"
	// The secrets the website runs with, as a .env file, and the name of the
	// environment they are the secrets of.
	PreviewSecretsEnv     = "SPRINTLESS_PREVIEW_SECRETS"
	PreviewSecretsNameEnv = "SPRINTLESS_PREVIEW_SECRETS_NAME"
)

// PreviewPort is the port a preview's container is asked on. What comes in
// there is passed on to the website, which listens on PORT inside.
const PreviewPort = "7701"
