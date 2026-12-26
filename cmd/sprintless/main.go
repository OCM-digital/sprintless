// Command sprintless is the single binary: the server, and the tool on a
// developer's machine with its agent and its terminal UI.
package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/OCM-digital/sprintless/internal/agent"
	"github.com/OCM-digital/sprintless/internal/backup"
	"github.com/OCM-digital/sprintless/internal/devbox"
	"github.com/OCM-digital/sprintless/internal/github"
	"github.com/OCM-digital/sprintless/internal/hetzner"
	"github.com/OCM-digital/sprintless/internal/model"
	"github.com/OCM-digital/sprintless/internal/netlify"
	"github.com/OCM-digital/sprintless/internal/offsite"
	"github.com/OCM-digital/sprintless/internal/review"
	"github.com/OCM-digital/sprintless/internal/runner"
	"github.com/OCM-digital/sprintless/internal/server"
	"github.com/OCM-digital/sprintless/internal/tui"
	"github.com/OCM-digital/sprintless/internal/vault"
	"github.com/OCM-digital/sprintless/templates"
)

const usage = `Sprintless: gates, not sprints.

On a developer's machine:
  sprintless                            Your changes on this machine: start one, switch, submit a pull request,
                                        and pick the folder each project is kept in. Works with the mouse.
                                        While it is open it keeps the folders in step with the server
  sprintless connect <url>              Connect this machine to a Sprintless server. The website gives you the
                                        whole line, with the -token that says the machine is yours
                    [-root folder]      Where projects are checked out, unless you pick a folder for one
  sprintless agent                      Keep project folders, branches and checks in step with the server,
                                        without the window, for as long as it runs. The window does the same
  sprintless update                     Get the latest sprintless the server has now. It also updates itself

On the server:
  sprintless server [-addr host:port]   Run the website with made-up projects
                    [-every 20s]        How often GitHub is asked what has changed
  sprintless server -org <name>         Run it on a GitHub organization. An administrator adds its repositories
                                        as projects. The organization gets the templates that come with it, as
                                        the repositories sprintless-nextjs-template, sprintless-static-template
                                        and sprintless-stack-template.
                                        Reads these from the environment, or from a .env file where it is started:
                                          SPRINTLESS_GITHUB_APP_ID, SPRINTLESS_GITHUB_CLIENT_ID,
                                          SPRINTLESS_GITHUB_CLIENT_SECRET and SPRINTLESS_GITHUB_PRIVATE_KEY
                                          (the path of the key file) for the server's own GitHub App, which
                                          people then sign in through, and SPRINTLESS_URL, the address people
                                          reach the server at.
                                        Without an app it takes a personal token in GITHUB_TOKEN, and nobody
                                        signs in
                    [-env file]         Read the settings from another file than .env
                                        For Sprintless Coder, the editor on the website, also:
                                          SPRINTLESS_PREVIEW_DOMAIN, a domain whose every name leads to this
                                          server, which the local servers of projects are shown under.
                                          Without it they are shown under the domain of SPRINTLESS_URL;
                                          SPRINTLESS_DEV_MEMORY and SPRINTLESS_DEV_CPUS, what a development
                                          environment on the server may use, as Docker writes them (4g, 2)
                                        For the previews, a change that is submitted shown running on the
                                        server to whoever approves it, which need Docker and the same domain:
                                          SPRINTLESS_PREVIEW_MAX, how many run at a time (4) until an administrator says, and
                                          SPRINTLESS_PREVIEW_IDLE, how long one runs with nobody looking (3h);
                                          the rest sleep until someone opens them. SPRINTLESS_PREVIEW_MEMORY
                                          and SPRINTLESS_PREVIEW_CPUS, what one may use, as Docker writes them
  sprintless backup -org <name>         Make a backup of the server's setup now, where the server is started:
                                        the settings, the state, the vault with its key and the key of the
                                        GitHub App, as one file locked with a passphrase, in the bucket an
                                        administrator has named on the administration page. The server makes
                                        one by itself whenever something has changed
  sprintless restore -org <name>        Put the newest backup's files back, in the folder the server is to be
                    [-to folder]        started in. It asks where the backups are and for the passphrase.
                    [-list]             -list shows the backups there are, -from takes another than the
                    [-from name] [-force]   newest, and -force writes over the files that are there

To develop Sprintless itself, "make up" runs the server on a Gitea in a container in place of GitHub.

  sprintless help                       Show this text
`

func main() {
	// Projects run their tools through mise, wherever it is installed.
	agent.FindTools()
	command := ""
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	var err error
	switch command {
	case "":
		err = runTUI()
	case "connect":
		err = runConnect(os.Args[2:])
	case "agent":
		if len(os.Args) > 2 && os.Args[2] == "install" {
			retireService()
			fmt.Println("sprintless no longer runs in the background. It does its work while it is open: run sprintless, or sprintless agent.")
		} else {
			err = runAgent()
		}
	case "update":
		err = runUpdate()
	case "from-zero":
		// The check that a project works where it has never been: run in
		// the project's folder, by Sprintless or by hand.
		dir, _ := os.Getwd()
		if err := agent.FromZero(context.Background(), dir, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "✗ "+err.Error())
			os.Exit(1)
		}
		fmt.Println("✓ The project works from zero")
	case "git-credential":
		err = runGitCredential(os.Args[2:])
	case "preview":
		// What the Sprintless server runs in the container of a preview:
		// the code is fetched by one, the website run by the other.
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		if len(os.Args) > 2 && os.Args[2] == "fetch" {
			err = agent.PreviewFetch(os.Stdout)
		} else {
			err = agent.PreviewServe(ctx, os.Stdout)
		}
		stop()
		if err != nil {
			fmt.Fprintln(os.Stdout, err)
			os.Exit(1)
		}
	case "server":
		runServer(os.Args[2:])
	case "backup":
		err = runBackup(os.Args[2:])
	case "restore":
		err = runRestore(os.Args[2:])
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", command, usage)
		os.Exit(2)
	}
	if errors.Is(err, agent.ErrNotConnected) {
		fmt.Fprintln(os.Stderr, "This machine is not connected to a Sprintless server yet. Run:\n\n  sprintless connect <address of the server>")
		os.Exit(1)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func runServer(args []string) {
	fs := flag.NewFlagSet("server", flag.ExitOnError)
	// Only this machine by default: without a GitHub App nobody signs in.
	addr := fs.String("addr", "127.0.0.1:7700", "address to listen on")
	org := fs.String("org", "", "the GitHub organization whose repositories can be added as projects")
	data := fs.String("data", "", "the file to keep pipelines, changes and results in (default: sprintless-<org>.json)")
	// GitHub allows an app about 5,000 requests an hour, and every project costs a handful each time.
	every := fs.Duration("every", 20*time.Second, "how often GitHub is asked what has changed; ask less often with many projects")
	env := fs.String("env", ".env", "the file the settings are read from")
	backupDir := fs.String("backups", "", "the folder the daily backups of the repositories are kept in (default: sprintless-<org>-backups, beside the data)")
	fs.Parse(args)

	if err := loadEnv(*env); err != nil {
		log.Fatal(err)
	}
	store := model.NewDemoStore()
	var login *server.Login
	var backups *backup.Keeper
	var opts server.Options
	// The changes that are shown running on this server, when its projects
	// are real ones.
	var previews *devbox.Previews
	// Where things that belong to this run of the server are kept: beside
	// the data, or for made-up projects where the server is started.
	beside := "sprintless-demo"
	if *org != "" {
		if *data == "" {
			*data = "sprintless-" + *org + ".json"
		}
		var gh *github.Client
		var err error
		where := "github.com/" + *org
		address := os.Getenv("SPRINTLESS_URL")
		if address == "" {
			address = "http://" + *addr
		}
		if forge := os.Getenv("SPRINTLESS_GITEA_URL"); forge != "" {
			// A Gitea stands in for GitHub while Sprintless itself is being
			// developed; dev/seed.sh fills it and writes these settings.
			where = strings.TrimRight(forge, "/") + "/" + *org
			gh = github.NewForGitea(forge, *org, os.Getenv("SPRINTLESS_GITEA_TOKEN"))
			id, secret := os.Getenv("SPRINTLESS_GITEA_CLIENT_ID"), os.Getenv("SPRINTLESS_GITEA_CLIENT_SECRET")
			if id == "" || secret == "" {
				log.Fatal("The Gitea needs SPRINTLESS_GITEA_CLIENT_ID and SPRINTLESS_GITEA_CLIENT_SECRET, of an OAuth2 application people sign in through")
			}
			signed := sha256.Sum256([]byte("sprintless sign-in\n" + secret))
			login = &server.Login{Identity: github.GiteaSignIn(forge, id, secret), Member: gh.Member, Org: *org, URL: address, Secret: signed[:]}
		} else if os.Getenv("SPRINTLESS_GITHUB_APP_ID") != "" {
			// A .env file is not read by a shell, so ~ is spelled out here.
			keyPath := os.Getenv("SPRINTLESS_GITHUB_PRIVATE_KEY")
			if rest, ok := strings.CutPrefix(keyPath, "~/"); ok {
				home, _ := os.UserHomeDir()
				keyPath = filepath.Join(home, rest)
			}
			app, err := github.LoadApp(os.Getenv("SPRINTLESS_GITHUB_APP_ID"), os.Getenv("SPRINTLESS_GITHUB_CLIENT_ID"),
				os.Getenv("SPRINTLESS_GITHUB_CLIENT_SECRET"), keyPath)
			if err != nil {
				log.Fatal(err)
			}
			gh = github.NewForApp(*org, app)
			// Signed with the client secret, so replacing that signs everyone out.
			secret := sha256.Sum256([]byte("sprintless sign-in\n" + app.ClientSecret))
			login = &server.Login{Identity: app, Member: gh.Member, Org: *org, URL: address, Secret: secret[:]}
		} else if token := os.Getenv("GITHUB_TOKEN"); token != "" {
			gh = github.New(*org, token)
			log.Print("No GitHub App is set up, so nobody signs in and anyone who reaches this server can use it")
		} else {
			log.Fatal("Set up the server's GitHub App (see sprintless help), or set GITHUB_TOKEN to a token that can read and write the organization")
		}
		if store, err = model.OpenStore(*data, gh); err != nil {
			log.Fatal(err)
		}
		store.Git = os.Getenv("SPRINTLESS_GIT")
		beside = strings.TrimSuffix(*data, ".json")
		opts.GitCredential = gh.GitCredential
		previews = &devbox.Previews{
			Wanted: store.Previews, Head: gh.BranchHead, Remote: gh.GitRemote, Secrets: store.PreviewSecrets, Log: log.Printf,
			Memory: os.Getenv("SPRINTLESS_PREVIEW_MEMORY"), CPUs: os.Getenv("SPRINTLESS_PREVIEW_CPUS"),
		}
		previews.Idle, _ = time.ParseDuration(os.Getenv("SPRINTLESS_PREVIEW_IDLE"))
		previews.Max, _ = strconv.Atoi(os.Getenv("SPRINTLESS_PREVIEW_MAX"))
		previews.MaxSet = store.PreviewMax
		previews.Shots = beside + "-shots"
		// The secrets of environments are kept in a vault beside the state.
		// Its key is kept apart: in SPRINTLESS_VAULT_KEY, or else in a file
		// of its own that is made the first time.
		key := os.Getenv("SPRINTLESS_VAULT_KEY")
		if key == "" {
			keyPath := strings.TrimSuffix(*data, ".json") + ".vault-key"
			if key, err = vault.LoadKey(keyPath); err != nil {
				log.Fatal(err)
			}
			log.Printf("The vault's key is in %s. Keep a copy of it somewhere else than the vault: without it the secrets cannot be read", keyPath)
		}
		if store.Vault, err = vault.Open(strings.TrimSuffix(*data, ".json")+".vault", key); err != nil {
			log.Fatal(err)
		}
		// SPRINTLESS_NETLIFY is set when something stands in for Netlify's API.
		store.Hosting = &netlify.Client{API: os.Getenv("SPRINTLESS_NETLIFY")}
		// Expansion machines are made at Hetzner. SPRINTLESS_HETZNER is a
		// stand-in for it, for trying things out.
		store.Cloud = &hetzner.Client{Base: os.Getenv("SPRINTLESS_HETZNER")}
		// An organization gets the templates built into this binary, each
		// where it has no repository of that name, so there is always
		// something to start a project from. Not being able to is no reason
		// to stay down.
		for _, t := range templates.All {
			if made, err := gh.StartTemplate(t.Name, t.About, t.Files()); err != nil {
				log.Printf("The template %s that comes with Sprintless was not put in the organization: %v", t.Name, err)
			} else if made {
				log.Printf("Put the template %s in the organization, which had no repository of that name", t.Name)
			} else if updated, err := gh.UpdateTemplate(t.Name, t.Files()); err != nil {
				// A newer Sprintless carries a newer template. The projects
				// started from it then offer to take what has changed.
				log.Printf("The template %s was not brought up to date: %v", t.Name, err)
			} else if updated {
				log.Printf("Brought the template %s up to what this Sprintless carries. Projects started from it can take the update", t.Name)
			}
		}
		// GitHub is asked now and then, not told to call back: that needs a
		// GitHub App, which comes before this runs on a real organization.
		// Every repository is listed, but only the ones that are projects are read.
		asked := map[string]bool{}
		sync := func() error {
			people, all, err := gh.List()
			if err != nil {
				return err
			}
			// A project goes with its repository, so one that the list
			// lacks is asked for by name before it is taken to be gone: the
			// list can be behind, as it is for a repository made a moment
			// ago, and a project's pipeline and release log are nowhere else.
			var gone []string
			for _, id := range store.ProjectIDs() {
				if slices.ContainsFunc(all, func(r model.Repository) bool { return r.Name == id }) {
					continue
				}
				if is, err := gh.Gone(id); err != nil || !is {
					all = append(all, model.Repository{Name: id})
				} else {
					gone = append(gone, id)
					log.Printf("The repository %s is no longer in %s, or the server may no longer see it. Its project goes with it", id, *org)
				}
			}
			var repos []model.Snapshot
			for _, id := range store.ProjectIDs() {
				if !slices.ContainsFunc(all, func(r model.Repository) bool { return r.Name == id }) {
					continue
				}
				snap, err := gh.Snapshot(id)
				if err != nil {
					return fmt.Errorf("%s: %w", id, err)
				}
				repos = append(repos, snap)
			}
			// Only what GitHub said is gone goes: a project that was added
			// while this was asked is not on the list, and stays.
			store.ApplyAsked(people, all, repos, gone)
			// A project made from a template on GitHub before Sprintless
			// remembered that is asked about once.
			for _, id := range store.Untemplated() {
				if asked[id] {
					continue
				}
				if template, commit, err := gh.StartedFrom(id); err == nil {
					asked[id] = true
					store.StartedFrom(id, template, commit)
				}
			}
			// A project started from a template is told when the template moves on.
			heads := map[string]string{}
			for _, template := range store.Templates() {
				if head, err := gh.Head(template); err == nil {
					heads[template] = head
				}
			}
			store.TemplateHeads(heads)
			return nil
		}
		if err := sync(); err != nil {
			log.Fatal(err)
		}
		log.Printf("Connected to %s; state is kept in %s", where, *data)
		if login != nil && os.Getenv("SPRINTLESS_GITEA_URL") == "" {
			log.Printf("People sign in with GitHub. The app must have %s as a callback URL", strings.TrimRight(login.URL, "/")+"/auth/github/callback")
		}
		go func() {
			for range time.Tick(*every) {
				if err := sync(); err != nil {
					log.Print(err)
				}
			}
		}()
		// A release that is on its way out is followed until the host says
		// it is out, or that it failed.
		go func() {
			for range time.Tick(5 * time.Second) {
				store.CheckDeploys()
			}
		}()
		// The AI reviews the server carries out itself, for changes that wait for one.
		reviewer := &review.Reviewer{Store: store, Source: gh, Log: log.Printf}
		go reviewer.Run(context.Background(), 30*time.Second)
		// The tests changes wait for on this server, and on GitHub as GitHub Actions.
		tests := &runner.Runner{Store: store, Source: gh, Actions: gh, Dir: strings.TrimSuffix(*data, ".json") + "-runs", Log: log.Printf}
		log.Printf("Tests on the Sprintless server run in %s", tests.Dir)
		go func() {
			// The server is a machine that runs projects too: what it lacks
			// for that is installed, or said in the log.
			agent.EnsureTools(context.Background(), log.Printf)
			tests.Run(context.Background(), 15*time.Second)
		}()
		// Every repository of the organization is backed up once a day.
		if *backupDir == "" {
			*backupDir = strings.TrimSuffix(*data, ".json") + "-backups"
		}
		backups = &backup.Keeper{Dir: *backupDir, Source: gh, Days: store.BackupDays, Log: log.Printf}
		log.Printf("The repositories are backed up every day to %s", *backupDir)
		go backups.Loop(context.Background(), 30*time.Minute)
		// The server's own setup is kept in an object store, once an
		// administrator has said which: what a new server needs to be where
		// this one is.
		opts.Offsite = &offsite.Keeper{Config: offsiteConfig(store, *org), Files: setupFiles(store, *env, *data), Org: *org, Log: log.Printf}
		if status := opts.Offsite.Status(); status.On {
			log.Printf("The server's setup is backed up to %s whenever it has changed, looked at every hour", status.Where)
		} else {
			log.Print("The server's setup is not backed up anywhere yet: an administrator says where on the administration page")
		}
		go opts.Offsite.Run(context.Background(), time.Hour)
	}
	// Where the machines Sprintless makes somewhere else reach it.
	opts.Address = os.Getenv("SPRINTLESS_URL")
	// A project's local server is shown on a name of its own under a domain.
	// Unless another is set, that is the address people reach the server
	// at: on this machine alone, the names under localhost.
	opts.PreviewDomain = strings.ToLower(strings.Trim(os.Getenv("SPRINTLESS_PREVIEW_DOMAIN"), ". "))
	if opts.PreviewDomain == "" {
		address := os.Getenv("SPRINTLESS_URL")
		if address == "" {
			address = "http://" + *addr
		}
		if u, err := url.Parse(address); err == nil {
			if host := strings.ToLower(u.Hostname()); host == "localhost" || net.ParseIP(host).IsLoopback() {
				opts.PreviewDomain = "localhost"
			} else if net.ParseIP(host) == nil && strings.Contains(host, ".") {
				// Names under a number lead nowhere; under a domain they can.
				opts.PreviewDomain = host
				log.Printf("Local servers are shown on names under %s: point *.%s at this server, and have the proxy in front of it answer for them", host, host)
			}
		}
	}
	if opts.PreviewDomain == "" {
		log.Print("Local servers cannot be shown through this server: set SPRINTLESS_URL to the address people reach it at, or SPRINTLESS_PREVIEW_DOMAIN to a domain whose every name leads to it")
	}
	// Development environments on this server, for whoever has no machine
	// of their own at hand: a container each, which reaches the server
	// through a socket beside the data. Without Docker there are none.
	who := *org
	if who == "" {
		who = "demo"
	}
	opts.Boxes = &devbox.Manager{
		Org: who, RunDir: beside + "-run", Log: log.Printf,
		Image: os.Getenv("SPRINTLESS_DEV_IMAGE"), Network: os.Getenv("SPRINTLESS_DEV_NETWORK"), Git: os.Getenv("SPRINTLESS_DEV_GIT"),
		Memory: os.Getenv("SPRINTLESS_DEV_MEMORY"), CPUs: os.Getenv("SPRINTLESS_DEV_CPUS"),
	}
	// A change that is submitted is shown running in a container of its own,
	// to whoever is to look at it before it is merged.
	if previews != nil {
		previews.Boxes = opts.Boxes
		opts.Previews = previews
	}
	// The requirements of every project are held against the purpose of the
	// project, as they are written and changed.
	scoper := &review.Scoper{Store: store, Log: log.Printf}
	go scoper.Run(context.Background(), 10*time.Second)
	handler := server.NewWith(store, login, backups, opts)
	if err := serveSocket(opts.Boxes.RunDir, handler); err != nil {
		log.Printf("Development environments on this server cannot reach it: %v", err)
		opts.Boxes.RunDir = ""
	}
	if previews != nil {
		go previews.Run(context.Background(), 30*time.Second)
	}
	log.Printf("Sprintless is running on http://%s", *addr)
	log.Fatal(http.ListenAndServe(*addr, handler))
}

// serveSocket has the server answer on a socket in dir as well, for the
// development environments it keeps: the folder is shared with their
// containers, and nothing else of the server is.
func serveSocket(dir string, handler http.Handler) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, devbox.Socket)
	// One left behind by a server that was stopped.
	os.Remove(path)
	listener, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	// The tool in a container runs as a user of its own.
	if err := os.Chmod(path, 0o666); err != nil {
		return err
	}
	go http.Serve(listener, handler)
	return nil
}

// runGitCredential is what git asks for a way in to a repository, in a
// development environment on the Sprintless server: git calls it as its
// credential helper, and it asks the server, which hands out a token for
// that one repository.
func runGitCredential(args []string) error {
	if len(args) == 0 || args[0] != "get" {
		return nil // nothing is stored or forgotten here
	}
	asked := map[string]string{}
	scan := bufio.NewScanner(os.Stdin)
	for scan.Scan() {
		if name, value, ok := strings.Cut(scan.Text(), "="); ok {
			asked[name] = value
		}
	}
	// The path is owner/name.git, and a project is called what its repository is.
	parts := strings.Split(strings.TrimSuffix(strings.Trim(asked["path"], "/"), ".git"), "/")
	cfg, err := agent.LoadConfig()
	if err != nil || len(parts) < 2 {
		return nil // git goes on without, and says what it lacks
	}
	username, password, err := agent.NewClient(cfg.Server, cfg.Token).GitCredential(parts[len(parts)-1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "sprintless:", err)
		return nil
	}
	fmt.Printf("username=%s\npassword=%s\n", username, password)
	return nil
}

// loadEnv sets what a file of NAME=value lines says, for the names that are
// not already set. A file that is not there is fine.
func loadEnv(path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSpace(line)
		name, value, ok := strings.Cut(line, "=")
		if line == "" || strings.HasPrefix(line, "#") || !ok {
			continue
		}
		name, value = strings.TrimSpace(strings.TrimPrefix(name, "export ")), strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		if _, set := os.LookupEnv(name); !set {
			os.Setenv(name, value)
		}
	}
	return nil
}

// runConnect remembers which server this machine belongs to and who sits at
// it, and tells the server about the machine.
func runConnect(args []string) error {
	fs := flag.NewFlagSet("connect", flag.ExitOnError)
	as := fs.String("as", "", "who you are, as the server knows you, on a server nobody signs in to")
	token := fs.String("token", os.Getenv("SPRINTLESS_TOKEN"), "what the website gave you to say this machine is yours")
	host, _ := os.Hostname()
	machine := fs.String("machine", host, "what this machine is called")
	home, _ := os.UserHomeDir()
	// A machine that is connected again keeps the folders it has.
	before, _ := agent.LoadConfig()
	if before.Root == "" {
		before.Root = filepath.Join(home, "sprintless")
	}
	root := fs.String("root", before.Root, "the folder projects are checked out in")
	fs.Parse(args)
	asked := false
	fs.Visit(func(f *flag.Flag) { asked = asked || f.Name == "root" })
	if fs.NArg() != 1 {
		return errors.New("usage: sprintless connect [-token token] <address of the server>")
	}
	address := fs.Arg(0)
	if !strings.Contains(address, "://") {
		address = "https://" + address
	}
	client := agent.NewClient(address, *token)
	signIn, me, err := client.Me()
	if err != nil {
		return err
	}
	if signIn {
		// The token says who you are.
		if me == "" {
			return fmt.Errorf("People sign in on %s. Open it in a browser, sign in and copy the line under \"Get sprintless on your machine\"", client.Server)
		}
		*as = me
	} else if *as == "" {
		// Nobody signs in on this server, so you say who you are.
		people, err := client.People()
		if err != nil {
			return err
		}
		fmt.Println("Who are you?")
		for i, p := range people {
			fmt.Printf("  %d  %s\n", i+1, p.Name)
		}
		fmt.Print("Number: ")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		n, err := strconv.Atoi(strings.TrimSpace(line))
		if err != nil || n < 1 || n > len(people) {
			return errors.New("that is not one of the numbers")
		}
		*as = people[n-1].Name
	}
	if err := client.AddMachine(*as, *machine); err != nil {
		return err
	}
	// Where projects go is the developer's to say; on a terminal they are asked.
	if info, err := os.Stdin.Stat(); !asked && err == nil && info.Mode()&os.ModeCharDevice != 0 {
		fmt.Printf("Where should projects be checked out? [%s]: ", agent.ShortPath(*root))
		if line, _ := bufio.NewReader(os.Stdin).ReadString('\n'); strings.TrimSpace(line) != "" {
			*root = line
		}
	}
	before.Root, _ = filepath.Abs(before.Root)
	cfg := agent.Config{Server: client.Server, User: *as, Machine: *machine, Root: before.Root, Folders: before.Folders, Token: client.Token}
	cfg = cfg.WithRoot(agent.ExpandPath(*root))
	if err := cfg.Save(); err != nil {
		return err
	}
	fmt.Printf("%s is now %s's machine on %s. Projects are checked out in %s; run sprintless to pick another folder for one.\n",
		cfg.Machine, cfg.User, cfg.Server, agent.ShortPath(cfg.Root))
	return nil
}

// newAgent returns the agent, which tells what it does to say and writes it
// down in the machine's activity, for the window to show.
func newAgent(cfg agent.Config, say func(string)) *agent.Agent {
	activity := agent.OpenActivity()
	log := func(line string) {
		say(line)
		activity.Add(line)
	}
	return &agent.Agent{Config: cfg, Client: agent.NewClient(cfg.Server, cfg.Token), Log: log, Reload: agent.LoadConfig,
		// A development environment the server keeps comes with what it needs.
		Tools: !agent.Managed()}
}

func runAgent() error {
	cfg, err := agent.LoadConfig()
	if err != nil {
		return err
	}
	updateFirst(cfg)
	// An open `sprintless` window does the agent's work too; wait until it is closed.
	if _, err := agent.Lock(true); err != nil {
		return err
	}
	log.Printf("The agent keeps the projects of %s on %s in step with %s", cfg.User, cfg.Machine, cfg.Server)
	// Asked to end, it stops the local servers it started before it goes.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	say := func(line string) { log.Print(line) }
	done := make(chan struct{})
	updating := make(chan struct{})
	go keepUpdated(cfg, say, func() {
		close(updating)
		stop()
		<-done
	})
	newAgent(cfg, say).Run(ctx)
	close(done)
	select {
	case <-updating:
		// The new sprintless takes this one's place in a moment.
		select {}
	default:
	}
	return nil
}

func runTUI() error {
	cfg, err := agent.LoadConfig()
	if err != nil {
		return err
	}
	// The agent that ran in the background before would hold on to the work.
	retireService()
	updateFirst(cfg)
	where := "another sprintless, which does the work while it is open"
	// The first sprintless open on the machine does the work, for as long as it is open.
	update := &tui.Update{Stop: func() {}}
	halt := func() {}
	if ok, _ := agent.Lock(false); ok {
		where = "this window, for as long as it is open"
		ctx, stop := context.WithCancel(context.Background())
		done := make(chan struct{})
		// Closed or replaced by a newer one, it first stops the local servers
		// it started. Left running, they would hold on to their ports.
		halt = func() {
			stop()
			<-done
		}
		defer halt()
		update.Stop = stop
		go func() {
			newAgent(cfg, func(string) {}).Run(ctx)
			close(done)
		}()
	}
	if self, err := agent.Installed(); err == nil {
		client := agent.NewClient(cfg.Server, cfg.Token)
		update.Every = updateEvery
		update.Newer = func() (bool, error) { return client.Newer(self) }
		update.Install = func() error { return client.Update(self) }
		update.Restart = func() {
			halt()
			restart(self)
		}
	}
	return tui.Run(cfg, agent.OpenActivity(), where, update)
}
