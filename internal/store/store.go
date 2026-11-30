// Package store keeps all data as JSON files on disk, one folder per profile.
// No database server and no external dependencies: deleting a profile means
// deleting its folder, and backing it up means copying it.
package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// File is a JSON document on disk guarded by a mutex.
type File[T any] struct {
	mu   sync.Mutex
	path string
	data T
}

// OpenFile loads path into a File, creating it with zero value if missing.
func OpenFile[T any](path string) (*File[T], error) {
	f := &File[T]{path: path}
	b, err := os.ReadFile(path)
	if err == nil && len(b) > 0 {
		if err := json.Unmarshal(b, &f.data); err != nil {
			return nil, fmt.Errorf("ler %s: %w", path, err)
		}
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return f, nil
}

// Read gives a callback read access to the data.
func (f *File[T]) Read(fn func(*T)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(&f.data)
}

// Update mutates the data and persists it atomically.
func (f *File[T]) Update(fn func(*T) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := fn(&f.data); err != nil {
		return err
	}
	return writeJSON(f.path, f.data)
}

// Get returns a deep copy of the data.
func (f *File[T]) Get() T {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out T
	b, _ := json.Marshal(f.data)
	_ = json.Unmarshal(b, &out)
	return out
}

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// NewID returns a short random hex id.
func NewID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

// Slug turns a name into a folder-safe slug.
func Slug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	repl := strings.NewReplacer("á", "a", "à", "a", "ã", "a", "â", "a", "é", "e", "ê", "e", "í", "i", "ó", "o", "ô", "o", "õ", "o", "ú", "u", "ç", "c", "ë", "e", "ü", "u")
	s = repl.Replace(s)
	s = slugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if s == "" {
		s = "perfil"
	}
	if len(s) > 40 {
		s = s[:40]
	}
	return s
}

// ---------- Root ----------

// Root is the data directory.
type Root struct {
	Dir      string
	mu       sync.Mutex
	index    *File[Index]
	profiles map[string]*ProfileStore
	Global   *File[GlobalConfig]
}

// Index lists all profiles.
type Index struct {
	Profiles []ProfileMeta `json:"profiles"`
}

// ProfileMeta is the summary shown on the start screen.
type ProfileMeta struct {
	ID           string    `json:"id"`
	DisplayName  string    `json:"display_name"`
	Headline     string    `json:"headline"`
	CreatedAt    time.Time `json:"created_at"`
	LastActive   time.Time `json:"last_active"`
	PinProtected bool      `json:"pin_protected"`
	Active       bool      `json:"active"` // onboarding confirmed
}

// OpenRoot opens or creates the data directory.
func OpenRoot(dir string) (*Root, error) {
	for _, d := range []string{dir, filepath.Join(dir, "profiles"), filepath.Join(dir, "cache")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	idx, err := OpenFile[Index](filepath.Join(dir, "index.json"))
	if err != nil {
		return nil, err
	}
	g, err := OpenFile[GlobalConfig](filepath.Join(dir, "global.json"))
	if err != nil {
		return nil, err
	}
	g.Update(func(c *GlobalConfig) error { c.applyDefaults(); return nil })
	return &Root{Dir: dir, index: idx, profiles: map[string]*ProfileStore{}, Global: g}, nil
}

// List returns profiles sorted by last activity.
func (r *Root) List() []ProfileMeta {
	idx := r.index.Get()
	sort.Slice(idx.Profiles, func(i, j int) bool { return idx.Profiles[i].LastActive.After(idx.Profiles[j].LastActive) })
	return idx.Profiles
}

// Meta returns one profile's meta.
func (r *Root) Meta(id string) (ProfileMeta, bool) {
	for _, p := range r.index.Get().Profiles {
		if p.ID == id {
			return p, true
		}
	}
	return ProfileMeta{}, false
}

// UpdateMeta changes a profile's meta.
func (r *Root) UpdateMeta(id string, fn func(*ProfileMeta)) error {
	return r.index.Update(func(idx *Index) error {
		for i := range idx.Profiles {
			if idx.Profiles[i].ID == id {
				fn(&idx.Profiles[i])
				return nil
			}
		}
		return fmt.Errorf("perfil %s não existe", id)
	})
}

// Create makes a new profile folder.
func (r *Root) Create(displayName string) (ProfileMeta, error) {
	base := Slug(displayName)
	id := base
	for i := 2; ; i++ {
		if _, err := os.Stat(filepath.Join(r.Dir, "profiles", id)); errors.Is(err, os.ErrNotExist) {
			break
		}
		id = fmt.Sprintf("%s-%d", base, i)
	}
	m := ProfileMeta{ID: id, DisplayName: displayName, CreatedAt: time.Now(), LastActive: time.Now()}
	if err := os.MkdirAll(filepath.Join(r.Dir, "profiles", id), 0o700); err != nil {
		return m, err
	}
	err := r.index.Update(func(idx *Index) error { idx.Profiles = append(idx.Profiles, m); return nil })
	return m, err
}

// Delete removes a profile and its folder.
func (r *Root) Delete(id string) error {
	r.mu.Lock()
	delete(r.profiles, id)
	r.mu.Unlock()
	if err := r.index.Update(func(idx *Index) error {
		out := idx.Profiles[:0]
		for _, p := range idx.Profiles {
			if p.ID != id {
				out = append(out, p)
			}
		}
		idx.Profiles = out
		return nil
	}); err != nil {
		return err
	}
	if id == "" || strings.Contains(id, "..") || strings.Contains(id, "/") {
		return errors.New("id inválido")
	}
	return os.RemoveAll(filepath.Join(r.Dir, "profiles", id))
}

// Profile opens (and caches) a profile store.
func (r *Root) Profile(id string) (*ProfileStore, error) {
	if _, ok := r.Meta(id); !ok {
		return nil, fmt.Errorf("perfil não encontrado")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if p, ok := r.profiles[id]; ok {
		return p, nil
	}
	p, err := openProfile(filepath.Join(r.Dir, "profiles", id), id)
	if err != nil {
		return nil, err
	}
	r.profiles[id] = p
	return p, nil
}

// Touch marks activity.
func (r *Root) Touch(id string) {
	_ = r.UpdateMeta(id, func(m *ProfileMeta) { m.LastActive = time.Now() })
}

// ---------- Profile store ----------

// ProfileStore groups the JSON files of one profile.
type ProfileStore struct {
	ID        string
	Dir       string
	Master    *File[MasterDoc]
	Config    *File[ProfileConfig]
	Jobs      *File[JobsDoc]
	Apps      *File[AppsDoc]
	Interview *File[InterviewDoc]
	Business  *File[BusinessDoc]
	Fiscal    *File[FiscalDoc]
}

func openProfile(dir, id string) (*ProfileStore, error) {
	p := &ProfileStore{ID: id, Dir: dir}
	var err error
	if p.Master, err = OpenFile[MasterDoc](filepath.Join(dir, "profile.json")); err != nil {
		return nil, err
	}
	if p.Config, err = OpenFile[ProfileConfig](filepath.Join(dir, "config.json")); err != nil {
		return nil, err
	}
	p.Config.Update(func(c *ProfileConfig) error { c.ApplyDefaults(); return nil })
	if p.Jobs, err = OpenFile[JobsDoc](filepath.Join(dir, "jobs.json")); err != nil {
		return nil, err
	}
	p.Jobs.Update(func(d *JobsDoc) error {
		if d.Jobs == nil {
			d.Jobs = map[string]*Job{}
		}
		return nil
	})
	if p.Apps, err = OpenFile[AppsDoc](filepath.Join(dir, "applications.json")); err != nil {
		return nil, err
	}
	if p.Interview, err = OpenFile[InterviewDoc](filepath.Join(dir, "interview.json")); err != nil {
		return nil, err
	}
	if p.Business, err = OpenFile[BusinessDoc](filepath.Join(dir, "business.json")); err != nil {
		return nil, err
	}
	if p.Fiscal, err = OpenFile[FiscalDoc](filepath.Join(dir, "fiscal.json")); err != nil {
		return nil, err
	}
	for _, d := range []string{"sources", "versions", "output"} {
		_ = os.MkdirAll(filepath.Join(dir, d), 0o700)
	}
	return p, nil
}

// Path joins a path inside the profile folder.
func (p *ProfileStore) Path(parts ...string) string {
	return filepath.Join(append([]string{p.Dir}, parts...)...)
}

// SaveVersion writes a snapshot of the master profile.
func (p *ProfileStore) SaveVersion(note string) {
	doc := p.Master.Get()
	doc.Note = note
	name := time.Now().Format("20060102-150405") + ".json"
	_ = writeJSON(p.Path("versions", name), doc)
}

// Versions lists saved snapshots, newest first.
func (p *ProfileStore) Versions() []string {
	entries, _ := os.ReadDir(p.Path("versions"))
	var out []string
	for _, e := range entries {
		out = append(out, strings.TrimSuffix(e.Name(), ".json"))
	}
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	return out
}

// RetentionSweep deletes old rejected jobs and unsent drafts.
func (p *ProfileStore) RetentionSweep(days int) {
	if days <= 0 {
		return
	}
	cut := time.Now().AddDate(0, 0, -days)
	p.Jobs.Update(func(d *JobsDoc) error {
		for id, j := range d.Jobs {
			if j.Status == JobRejected && j.UpdatedAt.Before(cut) {
				delete(d.Jobs, id)
			}
		}
		return nil
	})
	var drop []string
	p.Apps.Update(func(d *AppsDoc) error {
		out := d.Apps[:0]
		for _, a := range d.Apps {
			if a.Status == AppDraft && a.UpdatedAt.Before(cut) {
				drop = append(drop, a.ID)
				continue
			}
			out = append(out, a)
		}
		d.Apps = out
		return nil
	})
	for _, id := range drop {
		_ = os.RemoveAll(p.Path("output", id))
	}
}
