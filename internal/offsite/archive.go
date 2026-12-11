// Package offsite keeps a copy of the server's own setup somewhere else than
// the server: its state, its vault with the key, its settings and the key of
// its GitHub App, as one file in an object store. With that file and the
// passphrase it is locked with, a new server is where the old one was.
package offsite

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/scrypt"
)

// File is one file of the setup: where it is on the server, and what it is.
type File struct {
	Path string `json:"path"` // as the server names it, from where it is started or from the root
	What string `json:"what"` // for people, such as "the vault's key"
	Mode uint32 `json:"mode"`
	Size int    `json:"size"`
	Data []byte `json:"-"`
}

// Manifest says what a backup holds.
type Manifest struct {
	Made    time.Time `json:"made"`
	Host    string    `json:"host,omitempty"`
	Org     string    `json:"org,omitempty"`
	Folder  string    `json:"folder,omitempty"` // where the server was started
	Version string    `json:"version,omitempty"`
	Files   []File    `json:"files"`
}

// Read reads the files of the setup that are there. One that is not is left
// out: not every server has every one of them.
func Read(files []File) ([]File, error) {
	var read []File
	for _, f := range files {
		info, err := os.Stat(f.Path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if info.IsDir() {
			return nil, fmt.Errorf("%s is a folder, and a backup takes files", f.Path)
		}
		if f.Data, err = os.ReadFile(f.Path); err != nil {
			return nil, err
		}
		f.Mode, f.Size = uint32(info.Mode().Perm()), len(f.Data)
		read = append(read, f)
	}
	return read, nil
}

// Sum is the same for the same files with the same content.
func Sum(files []File) string {
	h := sha256.New()
	for _, f := range files {
		fmt.Fprintf(h, "%s\n%d\n", f.Path, len(f.Data))
		h.Write(f.Data)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

const magic = "sprintless backup 1\n"

// Pack makes one file of the files, locked with the passphrase.
func Pack(m Manifest, passphrase string) ([]byte, error) {
	if passphrase == "" {
		return nil, errors.New("a backup holds every token and key of the server, so it is not made without a passphrase to lock it with")
	}
	var plain bytes.Buffer
	zip := gzip.NewWriter(&plain)
	tw := tar.NewWriter(zip)
	about, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	add := func(name string, data []byte) error {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(data)), ModTime: m.Made}); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}
	if err := add("manifest.json", about); err != nil {
		return nil, err
	}
	for i, f := range m.Files {
		if err := add(fmt.Sprintf("files/%d", i), f.Data); err != nil {
			return nil, err
		}
	}
	if err := errors.Join(tw.Close(), zip.Close()); err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	aead, err := lock(passphrase, salt)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	rand.Read(nonce)
	out := append([]byte(magic), salt...)
	out = append(out, nonce...)
	return aead.Seal(out, nonce, plain.Bytes(), []byte(magic)), nil
}

// Unpack opens a backup with the passphrase it was locked with.
func Unpack(data []byte, passphrase string) (Manifest, error) {
	var m Manifest
	aead, err := lock(passphrase, nil)
	if err != nil {
		return m, err
	}
	head := len(magic) + 16 + aead.NonceSize()
	if len(data) < head || string(data[:len(magic)]) != magic {
		return m, errors.New("this is not a backup of a Sprintless server")
	}
	salt, nonce := data[len(magic):len(magic)+16], data[len(magic)+16:head]
	if aead, err = lock(passphrase, salt); err != nil {
		return m, err
	}
	plain, err := aead.Open(nil, nonce, data[head:], []byte(magic))
	if err != nil {
		return m, errors.New("the passphrase does not open this backup: it is another than the one it was locked with, or the file is damaged")
	}
	zip, err := gzip.NewReader(bytes.NewReader(plain))
	if err != nil {
		return m, err
	}
	tr := tar.NewReader(zip)
	contents := map[string][]byte{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return m, err
		}
		if contents[h.Name], err = io.ReadAll(tr); err != nil {
			return m, err
		}
	}
	if err := json.Unmarshal(contents["manifest.json"], &m); err != nil {
		return m, fmt.Errorf("the backup does not say what it holds: %w", err)
	}
	for i := range m.Files {
		data, ok := contents[fmt.Sprintf("files/%d", i)]
		if !ok {
			return m, fmt.Errorf("the backup lacks %s, which it says it holds", m.Files[i].Path)
		}
		m.Files[i].Data = data
	}
	return m, nil
}

// lock makes the lock a passphrase and a salt give. The passphrase is made
// slow to guess, since the file is kept where others keep theirs.
func lock(passphrase string, salt []byte) (interface {
	NonceSize() int
	Seal(dst, nonce, plaintext, additionalData []byte) []byte
	Open(dst, nonce, ciphertext, additionalData []byte) ([]byte, error)
}, error) {
	if salt == nil {
		salt = make([]byte, 16)
	}
	key, err := scrypt.Key([]byte(passphrase), salt, 1<<15, 8, 1, chacha20poly1305.KeySize)
	if err != nil {
		return nil, err
	}
	return chacha20poly1305.NewX(key)
}

// Place says where each file of a backup goes on this machine: one the
// server named from where it was started goes under folder, and one it named
// from the root goes where it was.
func Place(m Manifest, folder string) []string {
	places := make([]string, len(m.Files))
	for i, f := range m.Files {
		places[i] = f.Path
		if !filepath.IsAbs(f.Path) {
			places[i] = filepath.Join(folder, f.Path)
		}
	}
	return places
}

// Restore writes the files of a backup where Place says. A file that is
// there already is left alone, and nothing is written, unless force is set.
func Restore(m Manifest, folder string, force bool) ([]string, error) {
	places := Place(m, folder)
	if !force {
		for i, place := range places {
			if had, err := os.ReadFile(place); err == nil && !bytes.Equal(had, m.Files[i].Data) {
				return nil, fmt.Errorf("%s is there already, with something else in it. Nothing was written. Run it again with -force to put the backup's in its place, or with -to and another folder", place)
			}
		}
	}
	for i, place := range places {
		if err := os.MkdirAll(filepath.Dir(place), 0o755); err != nil {
			return nil, err
		}
		mode := os.FileMode(m.Files[i].Mode).Perm()
		if mode == 0 {
			mode = 0o600
		}
		if err := os.WriteFile(place, m.Files[i].Data, mode); err != nil {
			return nil, err
		}
		if err := os.Chmod(place, mode); err != nil {
			return nil, err
		}
	}
	return places, nil
}
