package github

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The app proves who it is with its key, gets a token for the organization
// and uses that until it is about to run out.
func TestAppActsOnTheOrganization(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "app.pem")
	os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0o600)

	granted := 0
	// signed checks that a request carries a note signed by the app's key.
	signed := func(r *http.Request) bool {
		parts := strings.Split(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), ".")
		if len(parts) != 3 {
			return false
		}
		sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
		sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		var claims struct {
			Iss string `json:"iss"`
			Exp int64  `json:"exp"`
		}
		data, _ := base64.RawURLEncoding.DecodeString(parts[1])
		json.Unmarshal(data, &claims)
		return rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, sum[:], sig) == nil && claims.Iss == "42" && claims.Exp > time.Now().Unix()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /orgs/acme/installation", func(w http.ResponseWriter, r *http.Request) {
		if !signed(r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"id": 7}`)
	})
	mux.HandleFunc("POST /app/installations/7/access_tokens", func(w http.ResponseWriter, r *http.Request) {
		if !signed(r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		granted++
		fmt.Fprintf(w, `{"token": "granted-%d", "expires_at": %q}`, granted, time.Now().Add(time.Hour).Format(time.RFC3339))
	})
	mux.HandleFunc("GET /orgs/acme/members/{login}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != fmt.Sprintf("Bearer granted-%d", granted) || r.PathValue("login") != "anna" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	// Signing in: the code is swapped for a token, and the token says who.
	mux.HandleFunc("POST /login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		if body["client_id"] != "client" || body["client_secret"] != "secret" || body["code"] != "good" {
			fmt.Fprint(w, `{"error": "bad_verification_code", "error_description": "The code is incorrect or expired."}`)
			return
		}
		fmt.Fprint(w, `{"access_token": "users-token"}`)
	})
	mux.HandleFunc("GET /user", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer users-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"login": "anna"}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	app, err := LoadApp("42", "client", "secret", path)
	if err != nil {
		t.Fatal(err)
	}
	app.API, app.Web = srv.URL, srv.URL
	c := NewForApp("acme", app)

	for login, want := range map[string]bool{"anna": true, "stranger": false} {
		if got, err := c.Member(login); err != nil || got != want {
			t.Errorf("Member(%s) = %v, %v", login, got, err)
		}
	}
	if granted != 1 {
		t.Errorf("a token was fetched %d times for two calls, want 1", granted)
	}
	// A token that is about to run out is replaced.
	c.until = time.Now().Add(time.Minute)
	if ok, err := c.Member("anna"); !ok || err != nil || granted != 2 {
		t.Errorf("after the token ran out: member %v, %v, fetched %d times", ok, err, granted)
	}

	if login, err := app.User("good", "http://here/callback"); login != "anna" || err != nil {
		t.Errorf("User = %q, %v", login, err)
	}
	if _, err := app.User("bad", "http://here/callback"); err == nil || !strings.Contains(err.Error(), "incorrect or expired") {
		t.Errorf("a bad code: %v", err)
	}
	if got := app.AuthorizeURL("http://here/callback", "xyz"); !strings.Contains(got, "/login/oauth/authorize?") || !strings.Contains(got, "client_id=client") || !strings.Contains(got, "state=xyz") {
		t.Errorf("AuthorizeURL = %s", got)
	}

	// An organization that has not installed the app is told so.
	if _, err := NewForApp("other", app).Member("anna"); err == nil || !strings.Contains(err.Error(), "not installed on other") {
		t.Errorf("an organization without the app: %v", err)
	}
	if _, err := LoadApp("42", "client", "secret", filepath.Join(t.TempDir(), "none.pem")); err == nil {
		t.Error("a key file that is not there was accepted")
	}
}

// A machine whose clock has drifted still gets its token: GitHub turns down a
// note that runs out too far ahead by its own clock, and says what its clock
// is, so the note is written again by that.
func TestAppKeepsToGitHubsClock(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "app.pem")
	os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0o600)

	for _, drift := range []time.Duration{-3 * time.Minute, 20 * time.Minute} {
		// GitHub's clock is this far from the machine's.
		clock := func() time.Time { return time.Now().Add(drift) }
		turnedDown, granted := 0, 0
		// timely is GitHub's rule: written no later than now, and running out within ten minutes.
		timely := func(w http.ResponseWriter, r *http.Request) bool {
			w.Header().Set("Date", clock().UTC().Format(http.TimeFormat))
			parts := strings.Split(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), ".")
			var claims struct {
				Iat int64 `json:"iat"`
				Exp int64 `json:"exp"`
			}
			if len(parts) == 3 {
				data, _ := base64.RawURLEncoding.DecodeString(parts[1])
				json.Unmarshal(data, &claims)
			}
			now := clock().Unix()
			if claims.Iat > now || claims.Exp <= now || claims.Exp > now+600 {
				turnedDown++
				w.WriteHeader(http.StatusUnauthorized)
				fmt.Fprint(w, `{"message": "'Expiration time' claim ('exp') is too far in the future"}`)
				return false
			}
			return true
		}
		mux := http.NewServeMux()
		mux.HandleFunc("GET /orgs/acme/installation", func(w http.ResponseWriter, r *http.Request) {
			if timely(w, r) {
				fmt.Fprint(w, `{"id": 7}`)
			}
		})
		mux.HandleFunc("POST /app/installations/7/access_tokens", func(w http.ResponseWriter, r *http.Request) {
			if timely(w, r) {
				granted++
				fmt.Fprintf(w, `{"token": "granted", "expires_at": %q}`, clock().Add(time.Hour).Format(time.RFC3339))
			}
		})
		srv := httptest.NewServer(mux)
		app, err := LoadApp("42", "client", "secret", path)
		if err != nil {
			t.Fatal(err)
		}
		app.API = srv.URL
		if token, _, err := app.installationToken("acme"); err != nil || token != "granted" {
			t.Fatalf("with GitHub's clock %v from ours: token %q, %v", drift, token, err)
		}
		if turnedDown != 1 {
			t.Errorf("with GitHub's clock %v from ours: turned down %d times, want once", drift, turnedDown)
		}
		// From then on the note is written by GitHub's clock straight away.
		if token, err := app.repositoryToken("acme", "site"); err != nil || token != "granted" {
			t.Fatalf("with GitHub's clock %v from ours, the second time: token %q, %v", drift, token, err)
		}
		if turnedDown != 1 || granted != 2 {
			t.Errorf("with GitHub's clock %v from ours: turned down %d times and granted %d, want 1 and 2", drift, turnedDown, granted)
		}
		srv.Close()
	}
}
