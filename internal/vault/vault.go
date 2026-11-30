// Package vault stores personal data and secrets encrypted with AES-256-GCM.
// The key is either a random key file (default) or derived from a PIN with
// PBKDF2-SHA256. Contacts never leave the vault except at render/send time.
package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// ErrLocked means a PIN is required.
var ErrLocked = errors.New("cofre bloqueado: introduza o PIN do perfil")

// ErrBadPIN means decryption failed.
var ErrBadPIN = errors.New("PIN incorreto")

// Personal is the personal data of a profile.
type Personal struct {
	Name       string `json:"name"`
	Email      string `json:"email"`
	Phone      string `json:"phone"`
	LinkedIn   string `json:"linkedin"`
	GitHub     string `json:"github"`
	Website    string `json:"website"`
	City       string `json:"city"`
	Country    string `json:"country"`
	Age        int    `json:"age"`
	FiscalIDs  string `json:"fiscal_ids"`
	GmailToken string `json:"gmail_token"` // JSON-encoded OAuth token
	GmailEmail string `json:"gmail_email"`
}

// Box is an encrypted JSON file.
type Box struct {
	mu   sync.Mutex
	dir  string
	name string
	key  []byte
}

const iterations = 600_000

func keyPath(dir, name string) string  { return filepath.Join(dir, name+".key") }
func saltPath(dir, name string) string { return filepath.Join(dir, name+".salt") }
func dataPath(dir, name string) string { return filepath.Join(dir, name+".enc") }

// HasPIN reports whether the box uses a PIN.
func HasPIN(dir, name string) bool {
	_, err := os.Stat(saltPath(dir, name))
	return err == nil
}

// Open opens a box. If it is PIN-protected, pin must be given.
func Open(dir, name, pin string) (*Box, error) {
	b := &Box{dir: dir, name: name}
	if HasPIN(dir, name) {
		if pin == "" {
			return nil, ErrLocked
		}
		salt, err := os.ReadFile(saltPath(dir, name))
		if err != nil {
			return nil, err
		}
		k, err := pbkdf2.Key(sha256.New, pin, salt, iterations, 32)
		if err != nil {
			return nil, err
		}
		b.key = k
		if _, err := os.Stat(dataPath(dir, name)); err == nil {
			var probe map[string]any
			if err := b.load(&probe); err != nil {
				return nil, ErrBadPIN
			}
		}
		return b, nil
	}
	k, err := os.ReadFile(keyPath(dir, name))
	if errors.Is(err, os.ErrNotExist) {
		k = make([]byte, 32)
		if _, err := rand.Read(k); err != nil {
			return nil, err
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(keyPath(dir, name), k, 0o600); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	b.key = k
	return b, nil
}

// SetPIN re-encrypts the box with a PIN (or removes the PIN when pin == "").
func (b *Box) SetPIN(pin string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	var data json.RawMessage
	if err := b.loadLocked(&data); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if pin == "" {
		k := make([]byte, 32)
		_, _ = rand.Read(k)
		if err := os.WriteFile(keyPath(b.dir, b.name), k, 0o600); err != nil {
			return err
		}
		_ = os.Remove(saltPath(b.dir, b.name))
		b.key = k
	} else {
		salt := make([]byte, 16)
		_, _ = rand.Read(salt)
		k, err := pbkdf2.Key(sha256.New, pin, salt, iterations, 32)
		if err != nil {
			return err
		}
		if err := os.WriteFile(saltPath(b.dir, b.name), salt, 0o600); err != nil {
			return err
		}
		_ = os.Remove(keyPath(b.dir, b.name))
		b.key = k
	}
	if len(data) == 0 {
		return nil
	}
	return b.saveLocked(data)
}

// Load decrypts into v.
func (b *Box) Load(v any) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	err := b.loadLocked(v)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (b *Box) load(v any) error { return b.loadLocked(v) }

func (b *Box) loadLocked(v any) error {
	raw, err := os.ReadFile(dataPath(b.dir, b.name))
	if err != nil {
		return err
	}
	blk, err := aes.NewCipher(b.key)
	if err != nil {
		return err
	}
	g, err := cipher.NewGCM(blk)
	if err != nil {
		return err
	}
	if len(raw) < g.NonceSize() {
		return errors.New("cofre corrompido")
	}
	plain, err := g.Open(nil, raw[:g.NonceSize()], raw[g.NonceSize():], nil)
	if err != nil {
		return err
	}
	return json.Unmarshal(plain, v)
}

// Save encrypts v.
func (b *Box) Save(v any) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.saveLocked(v)
}

func (b *Box) saveLocked(v any) error {
	plain, err := json.Marshal(v)
	if err != nil {
		return err
	}
	blk, err := aes.NewCipher(b.key)
	if err != nil {
		return err
	}
	g, err := cipher.NewGCM(blk)
	if err != nil {
		return err
	}
	nonce := make([]byte, g.NonceSize())
	_, _ = rand.Read(nonce)
	out := g.Seal(nonce, nonce, plain, nil)
	tmp := dataPath(b.dir, b.name) + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, dataPath(b.dir, b.name))
}

// ---------- Secrets (global API keys) ----------

// Secrets is a key-value map of API keys.
type Secrets struct {
	box *Box
	mu  sync.Mutex
	m   map[string]string
}

// OpenSecrets opens the global secrets box.
func OpenSecrets(dir string) (*Secrets, error) {
	b, err := Open(dir, "secrets", "")
	if err != nil {
		return nil, err
	}
	s := &Secrets{box: b, m: map[string]string{}}
	if err := b.Load(&s.m); err != nil {
		return nil, err
	}
	if s.m == nil {
		s.m = map[string]string{}
	}
	return s, nil
}

// Get returns a secret.
func (s *Secrets) Get(k string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m[k]
}

// Set stores a secret ("" deletes it).
func (s *Secrets) Set(k, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v == "" {
		delete(s.m, k)
	} else {
		s.m[k] = v
	}
	return s.box.Save(s.m)
}

// Has reports whether a secret is set.
func (s *Secrets) Has(k string) bool { return s.Get(k) != "" }
