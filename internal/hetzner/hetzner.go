// Package hetzner talks to Hetzner Cloud: it says what a machine can be
// made as, makes one that runs a script when it first starts, says how it
// is and takes it away. Sprintless makes its expansion machines with it.
package hetzner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/OCM-digital/sprintless/internal/model"
)

// Image is what a machine is made from. The script that sets a machine up
// is written for it.
const Image = "ubuntu-24.04"

// Client asks Hetzner. Every call is made with the token it is given, which
// is a project's API token with read and write.
type Client struct {
	// Base is where Hetzner's API is. Empty is the real one.
	Base string
	HTTP *http.Client
}

func (c *Client) call(token, method, path string, body, out any) error {
	base := c.Base
	if base == "" {
		base = "https://api.hetzner.cloud/v1"
	}
	var send io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		send = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, base+path, send)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("Hetzner could not be reached: %w", err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode >= 300 {
		var said struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		json.Unmarshal(data, &said)
		if said.Error.Message == "" {
			said.Error.Message = res.Status
		}
		return &Error{Status: res.StatusCode, Code: said.Error.Code, Message: said.Error.Message}
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

// Error is Hetzner saying no.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string { return "Hetzner says: " + e.Message }

func gone(err error) bool {
	e, ok := err.(*Error)
	return ok && e.Status == http.StatusNotFound
}

// Offers returns the sizes and the places a machine can be made as: the
// machines with shared processors of the kind most programs are built for,
// which is what a project is developed and tested on.
func (c *Client) Offers(token string) (model.CloudOffers, error) {
	var places struct {
		Locations []struct {
			Name    string `json:"name"`
			City    string `json:"city"`
			Country string `json:"country"`
		} `json:"locations"`
	}
	if err := c.call(token, "GET", "/locations", nil, &places); err != nil {
		return model.CloudOffers{}, err
	}
	var types struct {
		ServerTypes []struct {
			Name         string  `json:"name"`
			Cores        int     `json:"cores"`
			Memory       float64 `json:"memory"`
			Disk         int     `json:"disk"`
			Deprecated   bool    `json:"deprecated"`
			Architecture string  `json:"architecture"`
			CPUType      string  `json:"cpu_type"`
			Prices       []struct {
				Location string `json:"location"`
				Monthly  struct {
					Gross string `json:"gross"`
				} `json:"price_monthly"`
			} `json:"prices"`
		} `json:"server_types"`
	}
	if err := c.call(token, "GET", "/server_types?per_page=50", nil, &types); err != nil {
		return model.CloudOffers{}, err
	}
	offers := model.CloudOffers{Sizes: []model.CloudSize{}, Places: []model.CloudPlace{}}
	for _, l := range places.Locations {
		offers.Places = append(offers.Places, model.CloudPlace{ID: l.Name, Name: l.City + ", " + l.Country})
	}
	for _, t := range types.ServerTypes {
		if t.Deprecated || t.Architecture != "x86" || t.CPUType != "shared" || len(t.Prices) == 0 {
			continue
		}
		size := model.CloudSize{ID: t.Name, Cores: t.Cores, Memory: t.Memory, Disk: t.Disk, Monthly: map[string]string{}}
		for _, p := range t.Prices {
			size.Monthly[p.Location] = p.Monthly.Gross
		}
		offers.Sizes = append(offers.Sizes, size)
	}
	slices.SortFunc(offers.Sizes, func(a, b model.CloudSize) int {
		if a.Memory != b.Memory {
			return int(a.Memory*100) - int(b.Memory*100)
		}
		return strings.Compare(a.ID, b.ID)
	})
	return offers, nil
}

// firewall returns the firewall every machine of an organization's server
// is put behind, making it when it is not there. It has no rules, which at
// Hetzner means nothing gets in: the machines dial the server, and nothing
// dials them.
func (c *Client) firewall(token, org string) (int64, error) {
	name := "sprintless-" + org
	var found struct {
		Firewalls []struct {
			ID int64 `json:"id"`
		} `json:"firewalls"`
	}
	if err := c.call(token, "GET", "/firewalls?name="+name, nil, &found); err != nil {
		return 0, err
	}
	if len(found.Firewalls) > 0 {
		return found.Firewalls[0].ID, nil
	}
	var made struct {
		Firewall struct {
			ID int64 `json:"id"`
		} `json:"firewall"`
	}
	err := c.call(token, "POST", "/firewalls", map[string]any{
		"name":   name,
		"rules":  []any{},
		"labels": map[string]string{"sprintless": org},
	}, &made)
	return made.Firewall.ID, err
}

// Create makes a machine behind the firewall and starts it. The script is
// run on it once, as root, when it first starts.
func (c *Client) Create(token string, m model.CloudMachine) (int64, error) {
	wall, err := c.firewall(token, m.Org)
	if err != nil {
		return 0, fmt.Errorf("the firewall the machine goes behind: %w", err)
	}
	var made struct {
		Server struct {
			ID int64 `json:"id"`
		} `json:"server"`
	}
	err = c.call(token, "POST", "/servers", map[string]any{
		"name":               m.Name,
		"server_type":        m.Size,
		"location":           m.Place,
		"image":              Image,
		"user_data":          m.Script,
		"start_after_create": true,
		"firewalls":          []map[string]int64{{"firewall": wall}},
		"labels":             map[string]string{"sprintless": m.Org},
	}, &made)
	if err != nil {
		return 0, err
	}
	if made.Server.ID == 0 {
		return 0, fmt.Errorf("Hetzner made a machine and did not say which")
	}
	return made.Server.ID, nil
}

// State says how a machine is.
func (c *Client) State(token string, id int64) (string, error) {
	var got struct {
		Server struct {
			Status string `json:"status"`
		} `json:"server"`
	}
	err := c.call(token, "GET", "/servers/"+strconv.FormatInt(id, 10), nil, &got)
	switch {
	case gone(err):
		return model.CloudGone, nil
	case err != nil:
		return "", err
	}
	switch got.Server.Status {
	case "running":
		return model.CloudRunning, nil
	case "off", "stopping":
		return model.CloudOff, nil
	case "deleting":
		return model.CloudGone, nil
	}
	// initializing, starting, rebuilding, migrating and what comes later.
	return model.CloudStarting, nil
}

// Remove takes a machine away, with everything on it.
func (c *Client) Remove(token string, id int64) error {
	if err := c.call(token, "DELETE", "/servers/"+strconv.FormatInt(id, 10), nil, nil); err != nil && !gone(err) {
		return err
	}
	return nil
}
