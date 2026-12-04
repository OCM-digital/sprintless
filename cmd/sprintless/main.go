// Command sprintless is the single binary: the server, and the tool on a
// developer's machine with its agent and its terminal UI.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/OCM-digital/sprintless/internal/agent"
	"github.com/OCM-digital/sprintless/internal/github"
	"github.com/OCM-digital/sprintless/internal/model"
	"github.com/OCM-digital/sprintless/internal/server"
	"github.com/OCM-digital/sprintless/internal/tui"
)

const usage = `Sprintless: gates, not sprints.

On a developer's machine:
  sprintless                            Your changes on this machine: start one, switch, open a pull request
  sprintless connect [-as name] <url>   Connect this machine to a Sprintless server
  sprintless agent                      Keep project folders, branches and checks in step with the server
  sprintless agent install              Run the agent in the background from now on

On the server:
  sprintless server [-addr host:port]   Run the website with made-up projects
  sprintless server -org <name>         Run it on a GitHub organization: its repositories are the projects.
                                        Needs a token in GITHUB_TOKEN, such as GITHUB_TOKEN=$(gh auth token)

  sprintless help                       Show this text
`

func main() {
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
			err = installAgent()
		} else {
			err = runAgent()
		}
	case "server":
		runServer(os.Args[2:])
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
	// There is no login yet, so only listen on this machine by default.
	addr := fs.String("addr", "127.0.0.1:7700", "address to listen on")
	org := fs.String("org", "", "the GitHub organization whose repositories are the projects")
	data := fs.String("data", "", "the file to keep pipelines, changes and results in (default: sprintless-<org>.json)")
	fs.Parse(args)

	store := model.NewDemoStore()
	if *org != "" {
		token := os.Getenv("GITHUB_TOKEN")
		if token == "" {
			log.Fatal("Set GITHUB_TOKEN to a token that can read and write the organization, such as GITHUB_TOKEN=$(gh auth token)")
		}
		if *data == "" {
			*data = "sprintless-" + *org + ".json"
		}
		gh := github.New(*org, token)
		var err error
		if store, err = model.OpenStore(*data, gh); err != nil {
			log.Fatal(err)
		}
		// GitHub is asked now and then, not told to call back: that needs a
		// GitHub App, which comes before this runs on a real organization.
		sync := func() error {
			people, repos, err := gh.Read()
			if err == nil {
				store.Apply(people, repos)
			}
			return err
		}
		if err := sync(); err != nil {
			log.Fatal(err)
		}
		log.Printf("Connected to github.com/%s; state is kept in %s", *org, *data)
		go func() {
			for range time.Tick(20 * time.Second) {
				if err := sync(); err != nil {
					log.Print(err)
				}
			}
		}()
	}
	log.Printf("Sprintless is running on http://%s", *addr)
	log.Fatal(http.ListenAndServe(*addr, server.New(store)))
}

// runConnect remembers which server this machine belongs to and who sits at
// it, and tells the server about the machine.
func runConnect(args []string) error {
	fs := flag.NewFlagSet("connect", flag.ExitOnError)
	as := fs.String("as", "", "who you are, as the server knows you")
	host, _ := os.Hostname()
	machine := fs.String("machine", host, "what this machine is called")
	home, _ := os.UserHomeDir()
	root := fs.String("root", filepath.Join(home, "sprintless"), "the folder projects are kept in")
	fs.Parse(args)
	if fs.NArg() != 1 {
		return errors.New("usage: sprintless connect [-as name] <address of the server>")
	}
	address := fs.Arg(0)
	if !strings.Contains(address, "://") {
		address = "https://" + address
	}
	client := agent.NewClient(address)
	people, err := client.People()
	if err != nil {
		return err
	}
	// There is no login yet, so you say who you are.
	if *as == "" {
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
	cfg := agent.Config{Server: client.Server, User: *as, Machine: *machine, Root: *root}
	if err := cfg.Save(); err != nil {
		return err
	}
	fmt.Printf("%s is now %s's machine on %s. Projects are kept in %s.\n", cfg.Machine, cfg.User, cfg.Server, cfg.Root)
	return nil
}

func newAgent(cfg agent.Config, say func(string)) *agent.Agent {
	return &agent.Agent{Config: cfg, Client: agent.NewClient(cfg.Server), Log: say}
}

func runAgent() error {
	cfg, err := agent.LoadConfig()
	if err != nil {
		return err
	}
	// An open `sprintless` window does the agent's work too; wait until it is closed.
	if _, err := agent.Lock(true); err != nil {
		return err
	}
	log.Printf("The agent keeps %s in step with %s as %s on %s", cfg.Root, cfg.Server, cfg.User, cfg.Machine)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	newAgent(cfg, func(line string) { log.Print(line) }).Run(ctx)
	return nil
}

func runTUI() error {
	cfg, err := agent.LoadConfig()
	if err != nil {
		return err
	}
	notes := &tui.Notes{}
	where := "the background"
	// When no agent runs in the background, this window is the agent while it is open.
	if ok, _ := agent.Lock(false); ok {
		where = "this window, for as long as it is open"
		ctx, stop := context.WithCancel(context.Background())
		defer stop()
		go newAgent(cfg, notes.Add).Run(ctx)
	}
	return tui.Run(cfg, notes, where)
}

const unit = `[Unit]
Description=Sprintless agent

[Service]
ExecStart=%s agent
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
`

// installAgent makes systemd run the agent for this user from now on.
func installAgent() error {
	if _, err := agent.LoadConfig(); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	dir = filepath.Join(dir, "systemd", "user")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "sprintless-agent.service"), fmt.Appendf(nil, unit, exe), 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", "--now", "sprintless-agent.service"}} {
		if out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput(); err != nil {
			return fmt.Errorf("systemctl --user %s: %s", args[0], strings.TrimSpace(string(out)))
		}
	}
	fmt.Println("The agent now runs in the background. See what it does with: journalctl --user -u sprintless-agent -f")
	return nil
}
