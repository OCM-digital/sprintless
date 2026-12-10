package agent

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// holder is a program that listens on a port of this machine.
type holder struct {
	pid  int
	name string
}

var ssUser = regexp.MustCompile(`\("([^"]*)",pid=(\d+)`)

// holders returns the programs that listen on a port, as far as this user
// can see them: lsof and ss tell which program it is only for one's own.
func holders(port int) []holder {
	var found []holder
	add := func(pid int, name string) {
		if pid > 1 && pid != os.Getpid() && !slices.ContainsFunc(found, func(h holder) bool { return h.pid == pid }) {
			found = append(found, holder{pid: pid, name: name})
		}
	}
	// lsof is on a Mac and on most Linux machines: -F prints p<pid> and
	// c<command>, a line each.
	if out, err := exec.Command("lsof", "-nP", "-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN", "-F", "pc").Output(); err == nil || len(out) > 0 {
		pid := 0
		for _, line := range strings.Split(string(out), "\n") {
			switch {
			case strings.HasPrefix(line, "p"):
				pid, _ = strconv.Atoi(line[1:])
			case strings.HasPrefix(line, "c") && pid != 0:
				add(pid, line[1:])
				pid = 0
			}
		}
	}
	if len(found) == 0 {
		// Linux without lsof has ss.
		out, _ := exec.Command("ss", "-H", "-ltnp", "sport = :"+strconv.Itoa(port)).Output()
		for _, m := range ssUser.FindAllStringSubmatch(string(out), -1) {
			pid, _ := strconv.Atoi(m[2])
			add(pid, m[1])
		}
	}
	return found
}

// stoppable says whether this tool can stop what is on a port: the port
// when it can, and what the program there is called.
func stoppable(port int) (int, string) {
	found := holders(port)
	if len(found) == 0 {
		return 0, ""
	}
	return port, names(found)
}

func names(found []holder) string {
	var all []string
	for _, h := range found {
		if h.name != "" && !slices.Contains(all, h.name) {
			all = append(all, h.name)
		}
	}
	return strings.Join(all, " and ")
}

// freePort stops the programs that listen on a port, gently first, and
// returns what they were called. A port nothing is seen on is free already,
// as far as this tool can tell.
func freePort(port int) (string, error) {
	found := holders(port)
	if len(found) == 0 {
		return "", nil
	}
	for _, h := range found {
		if err := syscall.Kill(h.pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
			return "", fmt.Errorf("%s (process %d) could not be stopped: %v. Stop it yourself on that machine", h.name, h.pid, err)
		}
	}
	gone := func(wait time.Duration) bool {
		for until := time.Now().Add(wait); time.Now().Before(until); time.Sleep(100 * time.Millisecond) {
			if len(holders(port)) == 0 {
				return true
			}
		}
		return false
	}
	if !gone(5 * time.Second) {
		for _, h := range holders(port) {
			syscall.Kill(h.pid, syscall.SIGKILL)
		}
		if !gone(3 * time.Second) {
			return "", fmt.Errorf("%s did not stop when asked to. Stop it yourself on that machine", names(holders(port)))
		}
	}
	return names(found), nil
}
