package github

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"

	"golang.org/x/crypto/nacl/box"
)

// SetEnvironmentSecrets gives GitHub the secrets of an environment, so that
// what runs in GitHub Actions for that environment has them. GitHub keeps
// them and never hands them back, so this goes one way: every value is set
// again, and the names in gone are removed. The environment is made on
// GitHub when it is not there.
// KeepsSecrets reports whether secrets can be copied here. GitHub can; the
// Gitea that stands in for it when Sprintless is developed cannot.
func (c *Client) KeepsSecrets() bool { return !c.Gitea }

func (c *Client) SetEnvironmentSecrets(name, environment string, values map[string]string, gone []string) error {
	if c.Gitea {
		return errors.New("Gitea has no secrets per environment, so they are not copied there")
	}
	base := "/repos/" + c.Org + "/" + url.PathEscape(name) + "/environments/" + url.PathEscape(environment)
	if err := c.call("PUT", base, map[string]any{}, nil); err != nil {
		return err
	}
	// GitHub takes a value encrypted to a key of its own.
	var key struct {
		ID  string `json:"key_id"`
		Key string `json:"key"`
	}
	if err := c.call("GET", base+"/secrets/public-key", nil, &key); err != nil {
		return err
	}
	raw, err := base64.StdEncoding.DecodeString(key.Key)
	if err != nil || len(raw) != 32 {
		return errors.New("GitHub gave a key that secrets cannot be encrypted to")
	}
	for secret, value := range values {
		sealed, err := box.SealAnonymous(nil, []byte(value), (*[32]byte)(raw), rand.Reader)
		if err != nil {
			return err
		}
		body := map[string]any{"encrypted_value": base64.StdEncoding.EncodeToString(sealed), "key_id": key.ID}
		if err := c.call("PUT", base+"/secrets/"+url.PathEscape(secret), body, nil); err != nil {
			return fmt.Errorf("%s: %w", secret, err)
		}
	}
	for _, secret := range gone {
		if err := c.call("DELETE", base+"/secrets/"+url.PathEscape(secret), nil, nil); err != nil && !missing(err) {
			return fmt.Errorf("%s: %w", secret, err)
		}
	}
	return nil
}
