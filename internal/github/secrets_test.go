package github

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"golang.org/x/crypto/nacl/box"
)

// GitHub gets every value encrypted to its own key, and loses the ones that
// are gone.
func TestSetEnvironmentSecrets(t *testing.T) {
	public, private, _ := box.GenerateKey(rand.Reader)
	got := map[string]string{}
	var asked []string
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /repos/acme/webshop/environments/staging", func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, "environment")
		fmt.Fprint(w, `{}`)
	})
	mux.HandleFunc("GET /repos/acme/webshop/environments/staging/secrets/public-key", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"key_id": "k1", "key": %q}`, base64.StdEncoding.EncodeToString(public[:]))
	})
	mux.HandleFunc("PUT /repos/acme/webshop/environments/staging/secrets/{name}", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Value string `json:"encrypted_value"`
			Key   string `json:"key_id"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		sealed, _ := base64.StdEncoding.DecodeString(body.Value)
		text, ok := box.OpenAnonymous(nil, sealed, public, private)
		if !ok || body.Key != "k1" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		got[r.PathValue("name")] = string(text)
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("DELETE /repos/acme/webshop/environments/staging/secrets/{name}", func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, "remove "+r.PathValue("name"))
		if r.PathValue("name") == "NEVER_THERE" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	c := New("acme", "token")
	c.API = server.URL

	err := c.SetEnvironmentSecrets("webshop", "staging", map[string]string{"STRIPE_KEY": "sk_live", "EMPTY": ""}, []string{"OLD", "NEVER_THERE"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["STRIPE_KEY"] != "sk_live" || got["EMPTY"] != "" {
		t.Errorf("GitHub got %v", got)
	}
	if !slices.Equal(asked, []string{"environment", "remove OLD", "remove NEVER_THERE"}) {
		t.Errorf("asked = %v", asked)
	}
}
