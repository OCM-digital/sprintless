package hetzner_test

import (
	"strings"
	"testing"

	"github.com/OCM-digital/sprintless/internal/hetzner"
	"github.com/OCM-digital/sprintless/internal/hetzner/hetznertest"
	"github.com/OCM-digital/sprintless/internal/model"
)

func TestOffers(t *testing.T) {
	fake := hetznertest.NewFake("good")
	defer fake.Close()
	c := &hetzner.Client{Base: fake.URL}
	if _, err := c.Offers("bad"); err == nil || !strings.Contains(err.Error(), "unable to authenticate") {
		t.Errorf("a token Hetzner does not know: %v", err)
	}
	offers, err := c.Offers("good")
	if err != nil {
		t.Fatal(err)
	}
	// Only what a project is developed on: no machine for another kind of
	// chip, none with processors of its own, none Hetzner has stopped
	// selling. The smallest first.
	var sizes []string
	for _, s := range offers.Sizes {
		sizes = append(sizes, s.ID)
	}
	if strings.Join(sizes, " ") != "cx22 cx42" {
		t.Errorf("the sizes: %v", sizes)
	}
	if s := offers.Sizes[1]; s.Cores != 8 || s.Memory != 16 || s.Disk != 160 || s.Monthly["hel1"] != "19.9900" {
		t.Errorf("cx42: %+v", s)
	}
	// A size is only offered where it has a price.
	if _, there := offers.Sizes[0].Monthly["hel1"]; there {
		t.Errorf("cx22 in Helsinki: %+v", offers.Sizes[0])
	}
	if len(offers.Places) != 2 || offers.Places[0] != (model.CloudPlace{ID: "fsn1", Name: "Falkenstein, DE"}) {
		t.Errorf("the places: %+v", offers.Places)
	}
}

func TestMachine(t *testing.T) {
	fake := hetznertest.NewFake("good")
	defer fake.Close()
	c := &hetzner.Client{Base: fake.URL}
	id, err := c.Create("good", model.CloudMachine{Name: "vm-shop-anna", Size: "cx42", Place: "fsn1", Script: "#!/bin/bash\necho hello\n", Org: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	n, asked := fake.Machines()
	if n != 1 || asked["name"] != "vm-shop-anna" || asked["server_type"] != "cx42" || asked["location"] != "fsn1" || asked["image"] != hetzner.Image || asked["user_data"] != "#!/bin/bash\necho hello\n" || asked["start_after_create"] != true {
		t.Errorf("what Hetzner was asked for: %v", asked)
	}
	// It is behind the organization's firewall, which lets nothing in.
	wall := fake.Firewalls["sprintless-acme"]
	if walls, _ := asked["firewalls"].([]any); wall == 0 || len(walls) != 1 || walls[0].(map[string]any)["firewall"] != float64(wall) {
		t.Errorf("the firewall: %v, asked %v", fake.Firewalls, asked["firewalls"])
	}
	// The next machine goes behind the same one.
	second, err := c.Create("good", model.CloudMachine{Name: "vm-shop-jonas", Size: "cx22", Place: "fsn1", Org: "acme"})
	if err != nil || len(fake.Firewalls) != 1 {
		t.Errorf("a second machine: %v, firewalls %v", err, fake.Firewalls)
	}
	// Two machines cannot have one name.
	if _, err := c.Create("good", model.CloudMachine{Name: "vm-shop-anna", Size: "cx22", Place: "fsn1", Org: "acme"}); err == nil {
		t.Error("a name that is taken was made again")
	}

	for status, want := range map[string]string{"initializing": model.CloudStarting, "starting": model.CloudStarting, "running": model.CloudRunning, "off": model.CloudOff, "deleting": model.CloudGone} {
		fake.Set(id, status)
		if got, err := c.State("good", id); err != nil || got != want {
			t.Errorf("a machine Hetzner calls %s: %s %v", status, got, err)
		}
	}

	// Hetzner saying no is passed on; a machine that is gone already is fine.
	fake.Refuse = 500
	if err := c.Remove("good", id); err == nil {
		t.Error("Hetzner refused, and nobody was told")
	}
	if err := c.Remove("good", id); err != nil {
		t.Fatal(err)
	}
	if err := c.Remove("good", id); err != nil {
		t.Errorf("removing a machine that is gone: %v", err)
	}
	if got, err := c.State("good", id); err != nil || got != model.CloudGone {
		t.Errorf("a machine that is gone: %s %v", got, err)
	}
	if n, _ := fake.Machines(); n != 1 {
		t.Errorf("%d machines left, with %d", n, second)
	}
}
