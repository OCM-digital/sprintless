package server

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"html"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/OCM-digital/sprintless/internal/model"
)

// Identity is where people sign in: the server's GitHub App.
type Identity interface {
	// AuthorizeURL is where a person is sent to sign in.
	AuthorizeURL(redirect, state string) string
	// User returns who came back with the code.
	User(code, redirect string) (string, error)
}

// Login makes the server ask who you are. Without it anyone who can reach
// the server can do anything, which is only for trying Sprintless out.
type Login struct {
	Identity Identity
	// Member reports whether a person belongs to the organization. Only
	// members can sign in.
	Member func(login string) (bool, error)
	Org    string
	// URL is the address people reach the server at, such as
	// https://sprintless.example.com. GitHub sends them back to it.
	URL string
	// Secret signs the notes that say who a browser or a machine is. Changing
	// it signs everyone out.
	Secret []byte
}

const (
	sessionCookie = "sprintless"
	stateCookie   = "sprintless-state"
	// A browser stays signed in for a month, a developer's machine for a year.
	sessionLasts = 30 * 24 * time.Hour
	machineLasts = 365 * 24 * time.Hour
)

func (l *Login) redirect() string { return strings.TrimRight(l.URL, "/") + "/auth/github/callback" }
func (l *Login) secure() bool     { return strings.HasPrefix(l.URL, "https://") }

// sign writes a note saying who someone is, of a kind ("session" for a
// browser, "machine" for the sprintless tool), until a point in time.
func (l *Login) sign(kind, name string, until time.Time) string {
	enc := base64.RawURLEncoding
	note := enc.EncodeToString([]byte(kind + "\n" + name + "\n" + strconv.FormatInt(until.Unix(), 10)))
	mac := hmac.New(sha256.New, l.Secret)
	mac.Write([]byte(note))
	return note + "." + enc.EncodeToString(mac.Sum(nil))
}

// read returns who a note of the kind is about, if the server wrote it and it
// still holds.
func (l *Login) read(kind, token string) (string, bool) {
	enc := base64.RawURLEncoding
	note, sig, ok := strings.Cut(token, ".")
	if !ok {
		return "", false
	}
	mac := hmac.New(sha256.New, l.Secret)
	mac.Write([]byte(note))
	given, err := enc.DecodeString(sig)
	if err != nil || !hmac.Equal(given, mac.Sum(nil)) {
		return "", false
	}
	data, err := enc.DecodeString(note)
	parts := strings.Split(string(data), "\n")
	if err != nil || len(parts) != 3 || parts[0] != kind {
		return "", false
	}
	until, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || time.Now().Unix() > until {
		return "", false
	}
	return parts[1], true
}

// who returns the person a request comes from and whether it came from the
// sprintless tool on their machine, not from their browser.
func (l *Login) who(r *http.Request) (name string, machine, ok bool) {
	if token, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); found {
		name, ok = l.read("machine", token)
		return name, true, ok
	}
	if c, err := r.Cookie(sessionCookie); err == nil {
		name, ok = l.read("session", c.Value)
	}
	return name, false, ok
}

type userKey struct{}

// user returns who the request comes from. It is empty when the server does
// not ask.
func user(r *http.Request) string {
	name, _ := r.Context().Value(userKey{}).(string)
	return name
}

// guard lets only people who are signed in use the API, and only on the
// projects whose repository they have access to.
func (l *Login) guard(store *model.Store, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The website, the sign-in and the tool itself are for everyone; so
		// is asking who you are and what kind of server this is.
		// The widget another website shows has sessions of its own.
		if !strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api/me" || r.URL.Path == "/api/info" || strings.HasPrefix(r.URL.Path, "/api/widget/") || strings.HasPrefix(r.URL.Path, "/api/portal/") {
			next.ServeHTTP(w, r)
			return
		}
		name, _, ok := l.who(r)
		// Someone who has left the organization is no longer let in, even
		// though their browser or machine still says who they are.
		if !ok || !store.InOrganization(name) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Sign in to use Sprintless."})
			return
		}
		if rest, found := strings.CutPrefix(r.URL.Path, "/api/projects/"); found {
			id, _, _ := strings.Cut(rest, "/")
			if !store.Member(id, name) {
				// The same answer as for a project that does not exist.
				writeJSON(w, http.StatusNotFound, map[string]string{"error": fmt.Sprintf("project %q", id)})
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, name)))
	})
}

// routes adds signing in and out.
func (l *Login) routes(mux *http.ServeMux, store *model.Store) {
	mux.HandleFunc("GET /auth/github/login", func(w http.ResponseWriter, r *http.Request) {
		// The state comes back from GitHub with the person, and shows that
		// the sign-in was started from this browser.
		raw := make([]byte, 16)
		rand.Read(raw)
		state := hex.EncodeToString(raw)
		http.SetCookie(w, &http.Cookie{Name: stateCookie, Value: state, Path: "/auth/", MaxAge: 600, HttpOnly: true, Secure: l.secure(), SameSite: http.SameSiteLaxMode})
		http.Redirect(w, r, l.Identity.AuthorizeURL(l.redirect(), state), http.StatusFound)
	})

	mux.HandleFunc("GET /auth/github/callback", func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(stateCookie)
		http.SetCookie(w, &http.Cookie{Name: stateCookie, Path: "/auth/", MaxAge: -1})
		if err != nil || c.Value == "" || !hmac.Equal([]byte(c.Value), []byte(r.URL.Query().Get("state"))) {
			refuse(w, http.StatusBadRequest, "The sign-in was not started here, or it took too long.")
			return
		}
		name, err := l.Identity.User(r.URL.Query().Get("code"), l.redirect())
		if err != nil {
			refuse(w, http.StatusBadGateway, "GitHub did not confirm who you are: "+err.Error())
			return
		}
		member, err := l.Member(name)
		if err != nil {
			refuse(w, http.StatusBadGateway, "GitHub did not say whether you are a member of "+l.Org+": "+err.Error())
			return
		}
		if !member {
			refuse(w, http.StatusForbidden, name+" is not a member of "+l.Org+" on GitHub, and only members can sign in.")
			return
		}
		store.SignIn(name)
		http.SetCookie(w, &http.Cookie{
			Name: sessionCookie, Value: l.sign("session", name, time.Now().Add(sessionLasts)), Path: "/",
			MaxAge: int(sessionLasts.Seconds()), HttpOnly: true, Secure: l.secure(), SameSite: http.SameSiteLaxMode,
		})
		http.Redirect(w, r, "/", http.StatusFound)
	})

	mux.HandleFunc("POST /auth/logout", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1})
		w.WriteHeader(http.StatusNoContent)
	})

	// A note for the sprintless tool on one of the person's machines. Only a
	// browser can ask for one, so a machine cannot make more of itself.
	mux.HandleFunc("POST /api/me/machine-token", func(w http.ResponseWriter, r *http.Request) {
		name, machine, ok := l.who(r)
		if !ok || machine {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Sign in on the website to connect a machine."})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"token": l.sign("machine", name, time.Now().Add(machineLasts))})
	})
}

// refuse tells a person in the browser why they were not signed in.
func refuse(w http.ResponseWriter, status int, why string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>Sprintless</title><link rel="stylesheet" href="/style.css"><main><p class="denied">%s<br><br><a href="/">Back to Sprintless</a></p></main>`, html.EscapeString(why))
}
