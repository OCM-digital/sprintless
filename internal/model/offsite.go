package model

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"net/url"
	"path/filepath"
	"strings"
)

// SetupBackup is where the server's own setup is backed up to: a bucket in
// an object store that speaks S3, and the passphrase every backup is locked
// with. An administrator sets it on the administration page. With no bucket
// the setup is not backed up anywhere.
type SetupBackup struct {
	Endpoint   string   `json:",omitempty"` // such as https://fsn1.your-objectstorage.com
	Region     string   `json:",omitempty"` // for a store that wants one
	Bucket     string   `json:",omitempty"`
	AccessKey  string   `json:",omitempty"`
	SecretKey  string   `json:",omitempty"`
	Passphrase string   `json:",omitempty"`
	Days       int      `json:",omitempty"` // how long a backup is kept
	Files      []string `json:",omitempty"` // more files of the server to take along
}

// SetupBackupDays is how long a backup of the setup is kept until an
// administrator says otherwise.
const SetupBackupDays = 30

// Ready reports whether there is everything a backup needs.
func (b SetupBackup) Ready() bool {
	return b.Endpoint != "" && b.Bucket != "" && b.AccessKey != "" && b.SecretKey != "" && b.Passphrase != ""
}

// SetupBackupView is the same without what is secret: the secret key and the
// passphrase are set, and never shown again.
type SetupBackupView struct {
	Endpoint      string   `json:"endpoint"`
	Region        string   `json:"region"`
	Bucket        string   `json:"bucket"`
	AccessKey     string   `json:"accessKey"`
	SecretKeySet  bool     `json:"secretKeySet"`
	PassphraseSet bool     `json:"passphraseSet"`
	Days          int      `json:"days"`
	Files         []string `json:"files"`
	Ready         bool     `json:"ready"`
}

// SetupBackup returns where the setup is backed up to, secrets and all, for
// the server itself.
func (s *Store) SetupBackup() SetupBackup {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.setupBackup
	if b.Days == 0 {
		b.Days = SetupBackupDays
	}
	return b
}

// SetupBackupSettings returns it for an administrator to look at.
func (s *Store) SetupBackupSettings() SetupBackupView {
	b := s.SetupBackup()
	files := b.Files
	if files == nil {
		files = []string{}
	}
	return SetupBackupView{
		Endpoint: b.Endpoint, Region: b.Region, Bucket: b.Bucket, AccessKey: b.AccessKey,
		SecretKeySet: b.SecretKey != "", PassphraseSet: b.Passphrase != "", Days: b.Days, Files: files, Ready: b.Ready(),
	}
}

// newPassphrase makes a passphrase nobody can guess: thirty letters and
// digits in groups of five, without the ones that are mistaken for each other.
func newPassphrase() string {
	const letters = "abcdefghjkmnpqrstuvwxyz23456789"
	var b strings.Builder
	for i := range 30 {
		if i > 0 && i%5 == 0 {
			b.WriteByte('-')
		}
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(letters))))
		if err != nil {
			panic(err)
		}
		b.WriteByte(letters[n.Int64()])
	}
	return b.String()
}

// NewSetupPassphrase replaces the passphrase the backups are locked with by
// a new one, and returns it: this once, and never again. The backups that
// are there stay locked with the one they were made with.
func (s *Store) NewSetupPassphrase() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.setupBackup.Bucket == "" {
		return "", fmt.Errorf("Say where the setup is backed up to first: %w", ErrInvalid)
	}
	s.setupBackup.Passphrase = newPassphrase()
	s.save()
	return s.setupBackup.Passphrase, nil
}

// SetSetupBackup says where the setup is backed up to. A secret key that is
// left empty stays what it was, since nobody can read it back to type it
// again. The passphrase is not chosen by anyone: the first time, one is made
// and returned, this once and never again. With no bucket and no address the
// setup is no longer backed up, and the secrets are forgotten.
func (s *Store) SetSetupBackup(b SetupBackup) (passphrase string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b.Endpoint, b.Region, b.Bucket = strings.TrimRight(strings.TrimSpace(b.Endpoint), "/"), strings.TrimSpace(b.Region), strings.TrimSpace(b.Bucket)
	b.AccessKey, b.SecretKey = strings.TrimSpace(b.AccessKey), strings.TrimSpace(b.SecretKey)
	if b.Endpoint == "" && b.Bucket == "" {
		s.setupBackup = SetupBackup{}
		s.save()
		return "", nil
	}
	if b.SecretKey == "" {
		b.SecretKey = s.setupBackup.SecretKey
	}
	b.Passphrase = s.setupBackup.Passphrase
	if u, err := url.Parse(b.Endpoint); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return "", fmt.Errorf("The address of the object store is written as https://host, such as https://fsn1.your-objectstorage.com: %w", ErrInvalid)
	}
	for name, value := range map[string]string{"The bucket": b.Bucket, "The access key": b.AccessKey, "The secret key": b.SecretKey} {
		if value == "" {
			return "", fmt.Errorf("%s is missing: %w", name, ErrInvalid)
		}
	}
	if b.Days < 0 || b.Days > 3650 {
		return "", fmt.Errorf("Backups are kept for between 1 and 3650 days: %w", ErrInvalid)
	}
	var files []string
	for _, f := range b.Files {
		if f = strings.TrimSpace(f); f == "" {
			continue
		}
		if !filepath.IsAbs(f) {
			return "", fmt.Errorf("%s is not the whole path of a file on the server, which starts with a slash: %w", f, ErrInvalid)
		}
		files = append(files, filepath.Clean(f))
	}
	b.Files = files
	if b.Passphrase == "" {
		b.Passphrase = newPassphrase()
		passphrase = b.Passphrase
	}
	s.setupBackup = b
	s.save()
	return passphrase, nil
}
