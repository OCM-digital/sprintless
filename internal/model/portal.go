package model

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"slices"
	"strings"
)

// Portal lets one website, such as a customer portal, work with every project
// of the server without a key per project: it names a project by its
// repository. With the portal's key the website's server asks whether a
// repository is a project here, and for a session of that project's widget
// for one of its own users. As with a widget, the key itself is never kept.
type Portal struct {
	KeyHash string   `json:",omitempty"` // the SHA-256 of the key
	KeyEnd  string   `json:",omitempty"` // how the key ends, to recognise it by
	Origins []string `json:",omitempty"` // the websites that may show a project's widget
	// How many keys there have been. A session is of one key: what was
	// handed out with the key before does not hold after.
	Made int `json:",omitempty"`
}

// PortalView is the portal as an administrator sees it.
type PortalView struct {
	On      bool     `json:"on"`
	KeyEnd  string   `json:"keyEnd,omitempty"`
	Origins []string `json:"origins"`
}

// PortalKeyPrefix starts the portal's key, so it is recognised where it
// turns up, and told from the key of a project's widget.
const PortalKeyPrefix = "slp_"

// What starts the print of a session that was made with the portal's key.
const portalPrint = "portal."

func (s *Store) portalView() PortalView {
	v := PortalView{Origins: []string{}}
	if s.portal != nil && s.portal.KeyHash != "" {
		v.On, v.KeyEnd, v.Origins = true, s.portal.KeyEnd, append([]string{}, s.portal.Origins...)
	}
	return v
}

// PortalView returns the portal: whether a website has a key, and where it is.
func (s *Store) PortalView() PortalView {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.portalView()
}

// SetPortal says which websites the portal's key is for. The first time, and
// when renew asks for it, a new key is made and returned: it is shown this
// once and cannot be read again. A new key ends every session made with the
// old one.
func (s *Store) SetPortal(origins []string, renew bool) (PortalView, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := []string{}
	for _, o := range origins {
		if strings.TrimSpace(o) == "" {
			continue
		}
		o, err := origin(o)
		if err != nil {
			return PortalView{}, "", err
		}
		if !slices.Contains(kept, o) {
			kept = append(kept, o)
		}
	}
	if len(kept) == 0 {
		return PortalView{}, "", fmt.Errorf("Say which website the key is for, such as https://my.example.com: %w", ErrInvalid)
	}
	if len(kept) > MaxWidgetOrigins {
		return PortalView{}, "", fmt.Errorf("At most %d websites can have the key: %w", MaxWidgetOrigins, ErrInvalid)
	}
	p := Portal{}
	if s.portal != nil {
		p = *s.portal
	}
	p.Origins = kept
	key := ""
	if renew || p.KeyHash == "" {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return PortalView{}, "", err
		}
		key = PortalKeyPrefix + base64.RawURLEncoding.EncodeToString(raw)
		p.KeyHash, p.KeyEnd = keyHash(key), key[len(key)-4:]
		p.Made++
	}
	s.portal = &p
	s.save()
	return s.portalView(), key, nil
}

// ClosePortal takes the key away: the website it was for gets nothing more,
// and the sessions made with it stop holding.
func (s *Store) ClosePortal() PortalView {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.portal != nil {
		// How many keys there have been is kept, so a later key is a new one.
		s.portal = &Portal{Made: s.portal.Made}
	}
	s.save()
	return s.portalView()
}

// IsPortalKey reports whether the key is the portal's.
func (s *Store) IsPortalKey(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.portal == nil || s.portal.KeyHash == "" || !strings.HasPrefix(key, PortalKeyPrefix) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(keyHash(key)), []byte(s.portal.KeyHash)) == 1
}

// PortalProject is a project as the portal's website is told of it.
type PortalProject struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Repo string `json:"repo"`
}

// ProjectOfRepo returns the project a repository is, named as owner/name.
func (s *Store) ProjectOfRepo(repo string) (PortalProject, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return PortalProject{}, false
	}
	for _, p := range s.projects {
		if strings.EqualFold(p.Repo, repo) {
			return PortalProject{ID: p.ID, Name: p.Name, Repo: p.Repo}, true
		}
	}
	return PortalProject{}, false
}

// portalAccess is what a session made with the portal's key stands for.
// Callers hold s.mu.
func (s *Store) portalAccess(p *Project) (WidgetAccess, bool) {
	if s.portal == nil || s.portal.KeyHash == "" {
		return WidgetAccess{}, false
	}
	return WidgetAccess{
		Project: p.ID, Name: p.Name,
		Print:   fmt.Sprintf("%s%s.%d", portalPrint, s.portal.KeyHash[:16], s.portal.Made),
		Origins: slices.Clone(s.portal.Origins),
	}, true
}

// PortalWidgetOf returns a project's widget as the portal's website shows it,
// when the portal has a key. It needs no widget of the project's own.
func (s *Store) PortalWidgetOf(projectID string) (WidgetAccess, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return WidgetAccess{}, false
	}
	return s.portalAccess(p)
}

// IsPortalPrint reports whether a session's print is one of the portal's key.
func IsPortalPrint(print string) bool { return strings.HasPrefix(print, portalPrint) }
