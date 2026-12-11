package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/term"

	"github.com/OCM-digital/sprintless/internal/model"
	"github.com/OCM-digital/sprintless/internal/offsite"
)

// offsiteConfig says where the server's setup is backed up to, as an
// administrator has set it on the administration page.
func offsiteConfig(store *model.Store, org string) func() (offsite.Config, bool) {
	return func() (offsite.Config, bool) {
		b := store.SetupBackup()
		return offsite.Config{
			Store:  &offsite.S3{Endpoint: b.Endpoint, Region: b.Region, Bucket: b.Bucket, AccessKey: b.AccessKey, SecretKey: b.SecretKey},
			Prefix: "sprintless-" + org + "/", Passphrase: b.Passphrase, Days: b.Days,
		}, b.Ready()
	}
}

// setupFiles says which files make up the server's setup: with them, and
// the code on GitHub, a new server is where this one is.
func setupFiles(store *model.Store, env, data string) func() []offsite.File {
	beside := strings.TrimSuffix(data, ".json")
	return func() []offsite.File {
		files := []offsite.File{
			{Path: env, What: "the settings"},
			{Path: data, What: "the projects, their pipelines, changes and release logs, the people, and the tokens an administrator added"},
			{Path: beside + ".vault", What: "the vault with the secrets of the environments"},
			{Path: beside + ".vault-key", What: "the vault's key"},
		}
		if key := os.Getenv("SPRINTLESS_GITHUB_PRIVATE_KEY"); key != "" {
			if rest, ok := strings.CutPrefix(key, "~/"); ok {
				home, _ := os.UserHomeDir()
				key = filepath.Join(home, rest)
			}
			files = append(files, offsite.File{Path: key, What: "the private key of the server's GitHub App"})
		}
		// Whatever else an administrator has named: the service's unit, the
		// settings of the proxy in front of it.
		for _, extra := range store.SetupBackup().Files {
			files = append(files, offsite.File{Path: extra, What: "named by an administrator"})
		}
		return files
	}
}

// runBackup makes a backup of the server's setup now, from where the server
// is started.
func runBackup(args []string) error {
	fs := flag.NewFlagSet("backup", flag.ExitOnError)
	org := fs.String("org", "", "the GitHub organization the server runs on")
	data := fs.String("data", "", "the file the server keeps its state in (default: sprintless-<org>.json)")
	env := fs.String("env", ".env", "the file the server reads its settings from")
	fs.Parse(args)
	if *org == "" {
		return errors.New("Say which server: sprintless backup -org <name>, with the same -data and -env the server is started with")
	}
	if *data == "" {
		*data = "sprintless-" + *org + ".json"
	}
	if _, err := os.Stat(*data); err != nil {
		return fmt.Errorf("%s is not there. Run this where the server is started: %w", *data, err)
	}
	if err := loadEnv(*env); err != nil {
		return err
	}
	store, err := model.OpenStore(*data, nil)
	if err != nil {
		return err
	}
	k := &offsite.Keeper{Config: offsiteConfig(store, *org), Files: setupFiles(store, *env, *data), Org: *org,
		Log: func(format string, args ...any) { fmt.Printf(format+"\n", args...) }}
	_, err = k.Backup(true)
	return err
}

// ask asks whoever sits at the keyboard for something the environment does
// not say. What is secret is not shown while it is typed.
func ask(name, question string, secret bool) (string, error) {
	if value := os.Getenv(name); value != "" {
		return value, nil
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return "", fmt.Errorf("%s is not set, and there is nobody to ask", name)
	}
	fmt.Print(question + ": ")
	if secret {
		typed, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		return strings.TrimSpace(string(typed)), err
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimSpace(line), err
}

// runRestore fetches a backup of a server's setup and puts its files back.
// Where the backups are and what they are locked with is asked for: on a new
// machine there is nothing yet that knows.
func runRestore(args []string) error {
	fs := flag.NewFlagSet("restore", flag.ExitOnError)
	to := fs.String("to", ".", "the folder the server is started in, which its files are put in")
	from := fs.String("from", "", "the backup to take, as -list names it (default: the newest)")
	list := fs.Bool("list", false, "only show which backups there are")
	force := fs.Bool("force", false, "put the backup's files in place of the ones that are there")
	org := fs.String("org", "", "the GitHub organization the server ran on, which the backups are kept under")
	fs.Parse(args)
	if *org == "" {
		return errors.New("Say which server: sprintless restore -org <name>, the GitHub organization it ran on")
	}
	store := &offsite.S3{Region: os.Getenv("SPRINTLESS_BACKUP_S3_REGION")}
	prefix := "sprintless-" + *org + "/"
	var err error
	for _, q := range []struct {
		into           *string
		name, question string
		secret         bool
	}{
		{&store.Endpoint, "SPRINTLESS_BACKUP_S3_ENDPOINT", "The address of the object store (https://…)", false},
		{&store.Bucket, "SPRINTLESS_BACKUP_S3_BUCKET", "The bucket", false},
		{&store.AccessKey, "SPRINTLESS_BACKUP_S3_ACCESS_KEY", "The access key", false},
		{&store.SecretKey, "SPRINTLESS_BACKUP_S3_SECRET_KEY", "The secret key (not shown)", true},
	} {
		if *q.into, err = ask(q.name, q.question, q.secret); err != nil {
			return err
		}
	}
	all, err := offsite.Backups(store, prefix)
	if err != nil {
		return err
	}
	if len(all) == 0 {
		return fmt.Errorf("There is no backup in %s under %s. Is %s the organization the server ran on?", store.Where(), prefix, *org)
	}
	if *list {
		for _, o := range all {
			fmt.Printf("%s  %6d kB\n", strings.TrimPrefix(o.Key, prefix), (o.Size+1023)/1024)
		}
		return nil
	}
	name := all[len(all)-1].Key
	if *from != "" {
		name = prefix + strings.TrimPrefix(*from, prefix)
	}
	data, err := store.Get(name)
	if err != nil {
		return err
	}
	passphrase, err := ask("SPRINTLESS_BACKUP_PASSPHRASE", "The passphrase the backups are locked with (not shown)", true)
	if err != nil {
		return err
	}
	m, err := offsite.Unpack(data, passphrase)
	if err != nil {
		return err
	}
	places, err := offsite.Restore(m, *to, *force)
	if err != nil {
		return err
	}
	fmt.Printf("Restored the backup %s, made %s on %s:\n\n", strings.TrimPrefix(name, prefix), m.Made.Local().Format("2 January 2006 at 15:04"), m.Host)
	for i, place := range places {
		fmt.Printf("  %s\n      %s\n", place, m.Files[i].What)
	}
	fmt.Printf(`
The server is where it was when the backup was made, with where it is backed
up to and the passphrase as they were. Start it in %s as it was started before:

  sprintless server -org %s

What a backup does not hold, and a new machine needs: the sprintless program
itself, Docker for the previews, the proxy in front of the server and the DNS
that points at it, unless an administrator had named their files to be taken
along. The code is on GitHub, and the daily backups of the repositories start
anew.
`, *to, m.Org)
	return nil
}
