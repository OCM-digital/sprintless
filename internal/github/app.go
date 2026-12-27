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
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

// App is the GitHub App of one Sprintless server. People sign in through it,
// and the server acts on an organization as it. Every server has its own.
type App struct {
	ID           string // the App ID
	ClientID     string
	ClientSecret string
	Key          *rsa.PrivateKey

	API  string // https://api.github.com, or a stand-in when testing
	Web  string // https://github.com, or a stand-in when testing
	HTTP *http.Client
	// Gitea is true when people sign in through a Gitea that stands in for
	// GitHub. Then there is no app and no key, only somewhere to sign in.
	Gitea bool

	// ahead is how far GitHub's clock is ahead of this machine's, in
	// nanoseconds, once GitHub has turned the app down over the time.
	ahead atomic.Int64
}

// GiteaSignIn returns where people sign in when a Gitea at the address stands
// in for GitHub: an OAuth2 application made there.
func GiteaSignIn(address, clientID, clientSecret string) *App {
	address = strings.TrimRight(address, "/")
	return &App{
		ClientID: clientID, ClientSecret: clientSecret, Gitea: true,
		API: address + "/api/v1", Web: address, HTTP: &http.Client{Timeout: 20 * time.Second},
	}
}

// LoadApp returns the app with the private key GitHub gave for it, read from
// the file at keyPath.
func LoadApp(id, clientID, clientSecret, keyPath string) (*App, error) {
	if id == "" || clientID == "" || clientSecret == "" || keyPath == "" {
		return nil, errors.New("the GitHub App needs an App ID, a client ID, a client secret and a private key")
	}
	data, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("the GitHub App's private key: %w", err)
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, fmt.Errorf("%s is not a private key in PEM format", keyPath)
	}
	// GitHub hands out PKCS #1; a key that was converted is PKCS #8.
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		any8, err8 := x509.ParsePKCS8PrivateKey(block.Bytes)
		rsaKey, ok := any8.(*rsa.PrivateKey)
		if err8 != nil || !ok {
			return nil, fmt.Errorf("%s is not an RSA private key", keyPath)
		}
		key = rsaKey
	}
	return &App{
		ID: id, ClientID: clientID, ClientSecret: clientSecret, Key: key,
		API: "https://api.github.com", Web: "https://github.com", HTTP: &http.Client{Timeout: 20 * time.Second},
	}, nil
}

// jwt is how the app says who it is: a short-lived note signed with its key.
func (a *App) jwt(now time.Time) (string, error) {
	enc := base64.RawURLEncoding
	claims, _ := json.Marshal(map[string]any{
		// A minute back, in case this machine's clock is a little ahead of GitHub's.
		"iat": now.Add(-time.Minute).Unix(),
		"exp": now.Add(9 * time.Minute).Unix(),
		"iss": a.ID,
	})
	unsigned := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, a.Key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return unsigned + "." + enc.EncodeToString(sig), nil
}

// grant asks GitHub, as the app, for a token on the organization: one for what
// ask says, or for all the app may do when ask is nil.
//
// GitHub only takes the app's note when it was written and runs out close to
// now by GitHub's clock. So when GitHub says no and its clock is not this
// machine's, the note is written once more by GitHub's clock, which is then
// kept to: a machine whose clock has drifted still gets its token.
func (a *App) grant(org string, ask, out any) error {
	for again := false; ; again = true {
		jwt, err := a.jwt(time.Now().Add(time.Duration(a.ahead.Load())))
		if err != nil {
			return err
		}
		var installation struct {
			ID int64 `json:"id"`
		}
		err = send(a.HTTP, "GET", a.API+"/orgs/"+url.PathEscape(org)+"/installation", jwt, nil, &installation)
		if err == nil {
			err = send(a.HTTP, "POST", fmt.Sprintf("%s/app/installations/%d/access_tokens", a.API, installation.ID), jwt, ask, out)
		}
		var no *Error
		if again || !errors.As(err, &no) || no.Status != http.StatusUnauthorized || no.At.IsZero() {
			return err
		}
		// GitHub's clock counts whole seconds, so less than a few is no difference.
		ahead := time.Until(no.At)
		if ahead.Abs() < 5*time.Second {
			return err
		}
		a.ahead.Store(int64(ahead))
	}
}

// installationToken returns a token to act on the organization with, and when
// it stops working. The organization must have installed the app.
func (a *App) installationToken(org string) (string, time.Time, error) {
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	err := a.grant(org, nil, &out)
	if missing(err) {
		return "", time.Time{}, fmt.Errorf("the GitHub App is not installed on %s. Install it from the app's page on GitHub, under Install App", org)
	}
	return out.Token, out.ExpiresAt, err
}

// repositoryToken returns a token that reads and writes the code of one
// repository of the organization and nothing else, for an hour.
func (a *App) repositoryToken(org, repo string) (string, error) {
	var out struct {
		Token string `json:"token"`
	}
	ask := map[string]any{"repositories": []string{repo}, "permissions": map[string]string{"contents": "write"}}
	err := a.grant(org, ask, &out)
	return out.Token, err
}

// AuthorizeURL is where a person is sent to sign in. GitHub sends them back
// to redirect, with the state they left with.
func (a *App) AuthorizeURL(redirect, state string) string {
	query := url.Values{"client_id": {a.ClientID}, "redirect_uri": {redirect}, "state": {state}}
	if a.Gitea {
		query.Set("response_type", "code")
	}
	return a.Web + "/login/oauth/authorize?" + query.Encode()
}

// User returns the login of the person GitHub sent back with the code.
func (a *App) User(code, redirect string) (string, error) {
	var grant struct {
		AccessToken string `json:"access_token"`
		Description string `json:"error_description"`
	}
	ask := map[string]string{"client_id": a.ClientID, "client_secret": a.ClientSecret, "code": code, "redirect_uri": redirect}
	if a.Gitea {
		ask["grant_type"] = "authorization_code"
	}
	err := send(a.HTTP, "POST", a.Web+"/login/oauth/access_token", "", ask, &grant)
	if err != nil {
		return "", err
	}
	// GitHub answers 200 here even when it says no.
	if grant.AccessToken == "" {
		if grant.Description == "" {
			grant.Description = "GitHub did not accept the sign-in"
		}
		return "", &Error{Status: http.StatusUnauthorized, Message: grant.Description}
	}
	var user struct {
		Login string `json:"login"`
	}
	if err := send(a.HTTP, "GET", a.API+"/user", grant.AccessToken, nil, &user); err != nil {
		return "", err
	}
	if user.Login == "" {
		return "", errors.New("GitHub did not say who signed in")
	}
	return user.Login, nil
}
