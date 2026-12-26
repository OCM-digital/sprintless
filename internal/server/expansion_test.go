package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/OCM-digital/sprintless/internal/hetzner"
	"github.com/OCM-digital/sprintless/internal/hetzner/hetznertest"
	"github.com/OCM-digital/sprintless/internal/model"
)

// An administrator has a machine made at Hetzner for a developer and a
// project, and takes it away again. Hetzner is a stand-in.
func TestExpansionMachines(t *testing.T) {
	cloud := hetznertest.NewFake("good")
	defer cloud.Close()
	store, err := model.OpenStore(filepath.Join(t.TempDir(), "store.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	store.Cloud = &hetzner.Client{Base: cloud.URL}
	ready := []string{"setup", "up", "package"}
	store.Apply([]string{"anna", "jonas"}, []model.Repository{{Name: "webshop"}, {Name: "payroll"}}, []model.Snapshot{
		{ID: "webshop", Name: "Webshop", Repo: "acme/webshop", Members: []string{"anna", "jonas"}, Commands: ready, Suites: []string{"unit"}},
		{ID: "payroll", Name: "Payroll", Repo: "acme/payroll", Members: []string{"jonas"}, Commands: ready, Suites: []string{"unit"}},
	})
	login := &Login{
		Identity: github{}, Org: "acme", URL: "https://sprintless.test", Secret: []byte("secret"),
		Member: func(name string) (bool, error) { return true, nil },
	}
	h := NewWith(store, login, nil, Options{Address: "https://sprintless.test"})
	anna, jonas := session(signIn(t, h, "anna")), session(signIn(t, h, "jonas")) // anna is first, so the administrator

	type view struct {
		Problem string `json:"problem"`
		Token   struct {
			Set    bool   `json:"set"`
			Ending string `json:"ending"`
		} `json:"token"`
		Machines []model.ExpansionView `json:"machines"`
	}
	ask := func(who *http.Cookie, method, path, body string, want int) view {
		t.Helper()
		rec := as(h, who, "", method, path, body)
		if rec.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
		var v view
		json.Unmarshal(rec.Body.Bytes(), &v)
		return v
	}

	// Machines cost money, so only an administrator has to do with them.
	ask(jonas, "GET", "/api/expansion", "", http.StatusForbidden)
	ask(jonas, "POST", "/api/expansion/machines", `{"project":"webshop","person":"jonas","size":"cx22","place":"fsn1"}`, http.StatusForbidden)
	if v := ask(anna, "GET", "/api/expansion", "", 200); v.Problem != "" || v.Token.Set || len(v.Machines) != 0 {
		t.Errorf("before anything is set: %+v", v)
	}

	// Without a token nothing is made, and a token Hetzner does not take is not kept.
	ask(anna, "POST", "/api/expansion/machines", `{"project":"webshop","person":"anna","size":"cx22","place":"fsn1"}`, http.StatusBadRequest)
	ask(anna, "PUT", "/api/expansion/token", `{"token":"bad"}`, http.StatusBadRequest)
	ask(anna, "GET", "/api/expansion/offers", "", http.StatusBadRequest)
	if v := ask(anna, "PUT", "/api/expansion/token", `{"token":" a-long-token-that-is-good "}`, http.StatusBadRequest); v.Token.Set {
		t.Error("a wrong token was kept")
	}
	cloud.Token = "a-long-token-that-is-good"
	if v := ask(anna, "PUT", "/api/expansion/token", `{"token":" a-long-token-that-is-good "}`, 200); !v.Token.Set || v.Token.Ending != "good" {
		t.Errorf("the token: %+v", v.Token)
	}
	if rec := as(h, anna, "", "GET", "/api/expansion/offers", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"cx42"`) || !strings.Contains(rec.Body.String(), "Falkenstein") {
		t.Errorf("the offers: %d %s", rec.Code, rec.Body)
	}

	// Not for someone who cannot fetch the project, or who is no developer.
	ask(anna, "POST", "/api/expansion/machines", `{"project":"payroll","person":"anna","size":"cx22","place":"fsn1"}`, http.StatusBadRequest)
	ask(anna, "POST", "/api/expansion/machines", `{"project":"webshop","person":"jonas","size":"cx22","place":"fsn1"}`, http.StatusBadRequest)
	ask(anna, "POST", "/api/expansion/machines", `{"project":"webshop","person":"anna","size":"","place":"fsn1"}`, http.StatusBadRequest)
	ask(anna, "POST", "/api/expansion/machines", `{"project":"nothing","person":"anna","size":"cx22","place":"fsn1"}`, http.StatusNotFound)
	if n, _ := cloud.Machines(); n != 0 {
		t.Fatalf("%d machines were made that should not have been", n)
	}

	v := ask(anna, "POST", "/api/expansion/machines", `{"project":"webshop","person":"anna","size":"cx42","place":"fsn1"}`, 200)
	if len(v.Machines) != 1 {
		t.Fatalf("the machines: %+v", v.Machines)
	}
	m := v.Machines[0]
	if m.Machine != "vm-webshop-anna" || m.Project != "webshop" || m.ProjectName != "Webshop" || m.Person != "anna" || m.Size != "cx42" || m.Place != "fsn1" || m.State != model.CloudStarting || m.Online || m.MadeBy != "anna" {
		t.Errorf("the machine: %+v", m)
	}
	// It is one of the developer's machines, so nobody else takes the name.
	if p, _ := store.Person("anna"); !slices.Contains(p.Machines, "vm-webshop-anna") {
		t.Errorf("anna's machines: %v", p.Machines)
	}
	// One for each developer and project.
	ask(anna, "POST", "/api/expansion/machines", `{"project":"webshop","person":"anna","size":"cx22","place":"fsn1"}`, http.StatusBadRequest)

	// What the machine runs when it starts connects it to this server, as
	// the developer, for the one project.
	n, asked := cloud.Machines()
	script, _ := asked["user_data"].(string)
	if n != 1 || asked["name"] != "vm-webshop-anna" || !strings.HasPrefix(script, "#!/bin/bash\n") {
		t.Fatalf("what Hetzner was asked for: %d %v", n, asked)
	}
	for _, line := range []string{"server=https://sprintless.test\n", "machine=vm-webshop-anna\n", "SPRINTLESS_EXPANSION=webshop\n", "SPRINTLESS_GIT_FROM=https://github.com/\n", "SPRINTLESS_AS=\n", "docker.io"} {
		if !strings.Contains(script, line) {
			t.Errorf("the script lacks %q", line)
		}
	}
	if strings.Contains(script, "{{") {
		t.Errorf("the script has something left to fill in:\n%s", script)
	}
	token := regexp.MustCompile(`SPRINTLESS_TOKEN=(\S+)`).FindStringSubmatch(script)
	if token == nil {
		t.Fatalf("the script has no token:\n%s", script)
	}
	if rec := as(h, nil, token[1], "GET", "/api/me", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"name":"anna"`) {
		t.Errorf("the machine's token: %d %s", rec.Code, rec.Body)
	}

	// Shown as Hetzner has it, and as online once its tool is heard from.
	cloud.Set(m.CloudID, "running")
	if _, err := store.AddMachine("anna", "vm-webshop-anna"); err != nil {
		t.Fatal(err)
	}
	if v := ask(anna, "GET", "/api/expansion", "", 200); v.Machines[0].State != model.CloudRunning || !v.Machines[0].Online {
		t.Errorf("a machine that runs and has connected: %+v", v.Machines[0])
	}

	// While there are machines, the token they were made with stays, and so
	// does their project.
	ask(anna, "PUT", "/api/expansion/token", `{"token":""}`, http.StatusBadRequest)

	// When Hetzner refuses to remove it, it stays listed: it is still there.
	cloud.Refuse = 500
	ask(anna, "DELETE", "/api/expansion/machines/vm-webshop-anna", "", http.StatusBadGateway)
	if v := ask(anna, "GET", "/api/expansion", "", 200); len(v.Machines) != 1 {
		t.Errorf("a machine Hetzner kept is no longer listed: %+v", v.Machines)
	}
	if v := ask(anna, "DELETE", "/api/expansion/machines/vm-webshop-anna", "", 200); len(v.Machines) != 0 {
		t.Errorf("after removing it: %+v", v.Machines)
	}
	if n, _ := cloud.Machines(); n != 0 {
		t.Errorf("%d machines left at Hetzner", n)
	}
	if p, _ := store.Person("anna"); slices.Contains(p.Machines, "vm-webshop-anna") {
		t.Errorf("anna still has the machine: %v", p.Machines)
	}
	ask(anna, "DELETE", "/api/expansion/machines/vm-webshop-anna", "", http.StatusNotFound)
	if v := ask(anna, "PUT", "/api/expansion/token", `{"token":""}`, 200); v.Token.Set {
		t.Error("the token is still there")
	}

	// What is kept comes back when the server starts again.
	ask(anna, "PUT", "/api/expansion/token", `{"token":"a-long-token-that-is-good"}`, 200)
	ask(anna, "POST", "/api/expansion/machines", `{"project":"webshop","person":"anna","size":"cx22","place":"fsn1"}`, 200)
	again, err := model.OpenStore(store.Path, nil)
	if err != nil {
		t.Fatal(err)
	}
	again.Cloud = store.Cloud
	if set, ending := again.Hetzner(); !set || ending != "good" {
		t.Errorf("the token after a restart: %v %q", set, ending)
	}
	if e, ok := again.ExpansionOf("vm-webshop-anna"); !ok || e.Size != "cx22" || e.CloudID == 0 {
		t.Errorf("the machine after a restart: %+v %v", e, ok)
	}
}

// A machine reaches the server across the internet, so only over HTTPS.
func TestExpansionNeedsAnAddress(t *testing.T) {
	cloud := hetznertest.NewFake("good")
	defer cloud.Close()
	store, err := model.OpenStore(filepath.Join(t.TempDir(), "store.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	store.Cloud = &hetzner.Client{Base: cloud.URL}
	store.Apply([]string{"anna"}, []model.Repository{{Name: "webshop"}}, []model.Snapshot{{ID: "webshop", Name: "Webshop", Repo: "acme/webshop", Members: []string{"anna"}, Commands: []string{"setup", "up", "package"}}})
	for _, address := range []string{"", "http://sprintless.test"} {
		h := NewWith(store, nil, nil, Options{Address: address})
		if rec := do(t, h, "GET", "/api/expansion", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), "SPRINTLESS_URL") {
			t.Errorf("with the address %q: %d %s", address, rec.Code, rec.Body)
		}
		if rec := do(t, h, "POST", "/api/expansion/machines", `{"project":"webshop","person":"anna","size":"cx22","place":"fsn1"}`); rec.Code != http.StatusBadRequest {
			t.Errorf("a machine with the address %q: %d %s", address, rec.Code, rec.Body)
		}
	}
	if n, _ := cloud.Machines(); n != 0 {
		t.Errorf("%d machines were made", n)
	}
}

// Nothing that a shell would read as more than a word gets into the script
// a machine runs as root.
func TestExpansionScriptTakesWordsOnly(t *testing.T) {
	if _, err := ExpansionScript("https://sprintless.test", "vm-shop-anna", "anna", "shop", "abc.def_-", "https://github.com/"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"anna; rm -rf /", "$(reboot)", "a b", "a'b", "a\nb", "`id`"} {
		if _, err := ExpansionScript("https://sprintless.test", "vm-shop-anna", bad, "shop", "", "https://github.com/"); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%q got into the script: %v", bad, err)
		}
	}
}
