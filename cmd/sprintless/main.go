// Command sprintless is the single binary for the server, and later the
// runner and the CLI.
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"

	"github.com/OCM-digital/sprintless/internal/model"
	"github.com/OCM-digital/sprintless/internal/server"
)

const usage = `Sprintless: gates, not sprints.

Usage:
  sprintless server [-addr host:port]   Run the website (demo data for now)
  sprintless help                       Show this text
`

func main() {
	if len(os.Args) < 2 {
		fmt.Print(usage)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "server":
		runServer(os.Args[2:])
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
}

func runServer(args []string) {
	fs := flag.NewFlagSet("server", flag.ExitOnError)
	// There is no login yet, so only listen on this machine by default.
	addr := fs.String("addr", "127.0.0.1:7700", "address to listen on")
	fs.Parse(args)

	handler := server.New(model.NewDemoStore())
	log.Printf("Sprintless is running on http://%s", *addr)
	log.Fatal(http.ListenAndServe(*addr, handler))
}
