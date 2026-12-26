// Package hetznertest stands in for Hetzner in tests.
package hetznertest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
)

// Fake stands in for Hetzner in tests, here and where machines are made
// through the server: it keeps the machines and firewalls it is asked for
// in memory, and takes one token.
type Fake struct {
	*httptest.Server
	Token string

	mu sync.Mutex
	// Made is every machine that is there, by its number: what was asked for.
	Made map[int64]map[string]any
	// Firewalls is every firewall that was made, by name.
	Firewalls map[string]int64
	// Refuse, when set, is what the next request to remove a machine is answered with.
	Refuse int
	next   int64
}

// NewFake starts a stand-in that takes the token. Close it when done.
func NewFake(token string) *Fake {
	f := &Fake{Token: token, Made: map[int64]map[string]any{}, Firewalls: map[string]int64{}, next: 100}
	say := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	no := func(w http.ResponseWriter, status int, code, message string) {
		say(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /locations", func(w http.ResponseWriter, r *http.Request) {
		say(w, 200, map[string]any{"locations": []map[string]string{
			{"name": "fsn1", "city": "Falkenstein", "country": "DE"},
			{"name": "hel1", "city": "Helsinki", "country": "FI"},
		}})
	})
	mux.HandleFunc("GET /server_types", func(w http.ResponseWriter, r *http.Request) {
		price := func(place, gross string) map[string]any {
			return map[string]any{"location": place, "price_monthly": map[string]string{"gross": gross}}
		}
		say(w, 200, map[string]any{"server_types": []map[string]any{
			{"name": "cx42", "cores": 8, "memory": 16.0, "disk": 160, "architecture": "x86", "cpu_type": "shared", "prices": []any{price("fsn1", "19.9900"), price("hel1", "19.9900")}},
			{"name": "cx22", "cores": 2, "memory": 4.0, "disk": 40, "architecture": "x86", "cpu_type": "shared", "prices": []any{price("fsn1", "4.5900")}},
			{"name": "cax11", "cores": 2, "memory": 4.0, "disk": 40, "architecture": "arm", "cpu_type": "shared", "prices": []any{price("fsn1", "4.5900")}},
			{"name": "ccx13", "cores": 2, "memory": 8.0, "disk": 80, "architecture": "x86", "cpu_type": "dedicated", "prices": []any{price("fsn1", "14.8600")}},
			{"name": "cx11", "cores": 1, "memory": 2.0, "disk": 20, "architecture": "x86", "cpu_type": "shared", "deprecated": true, "prices": []any{price("fsn1", "3.0000")}},
		}})
	})
	mux.HandleFunc("GET /firewalls", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		found := []map[string]any{}
		if id, ok := f.Firewalls[r.URL.Query().Get("name")]; ok {
			found = append(found, map[string]any{"id": id})
		}
		say(w, 200, map[string]any{"firewalls": found})
	})
	mux.HandleFunc("POST /firewalls", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name  string `json:"name"`
			Rules []any  `json:"rules"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		defer f.mu.Unlock()
		if len(body.Rules) != 0 {
			no(w, 422, "invalid_input", "the stand-in only makes firewalls that let nothing in")
			return
		}
		f.next++
		f.Firewalls[body.Name] = f.next
		say(w, 201, map[string]any{"firewall": map[string]any{"id": f.next}})
	})
	mux.HandleFunc("POST /servers", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, m := range f.Made {
			if m["name"] == body["name"] {
				no(w, 409, "uniqueness_error", "server name is already used")
				return
			}
		}
		f.next++
		f.Made[f.next] = body
		say(w, 201, map[string]any{"server": map[string]any{"id": f.next, "status": "initializing"}})
	})
	mux.HandleFunc("GET /servers/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		f.mu.Lock()
		defer f.mu.Unlock()
		m, ok := f.Made[id]
		if !ok {
			no(w, 404, "not_found", fmt.Sprintf("server with ID '%d' not found", id))
			return
		}
		status, _ := m["status"].(string)
		if status == "" {
			status = "initializing"
		}
		say(w, 200, map[string]any{"server": map[string]any{"id": id, "status": status}})
	})
	mux.HandleFunc("DELETE /servers/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.Refuse != 0 {
			status := f.Refuse
			f.Refuse = 0
			no(w, status, "server_error", "something went wrong at Hetzner")
			return
		}
		if _, ok := f.Made[id]; !ok {
			no(w, 404, "not_found", "server not found")
			return
		}
		delete(f.Made, id)
		say(w, 200, map[string]any{"action": map[string]any{"status": "running"}})
	})
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ") != f.Token {
			no(w, 401, "unauthorized", "unable to authenticate")
			return
		}
		mux.ServeHTTP(w, r)
	}))
	return f
}

// Set says how a machine is, as Hetzner would: "running", "off".
func (f *Fake) Set(id int64, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if m, ok := f.Made[id]; ok {
		m["status"] = status
	}
}

// Machines returns how many machines there are, and what the only one was
// asked for when there is exactly one.
func (f *Fake) Machines() (int, map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, m := range f.Made {
		if len(f.Made) == 1 {
			return 1, m
		}
	}
	return len(f.Made), nil
}
