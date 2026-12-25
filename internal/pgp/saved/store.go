// Package saved keeps admin passwords on this computer, encrypted: in the OS keychain (macOS Keychain,
// Windows Credential Manager, the Secret Service of GNOME Keyring or KWallet on Linux) or, where there is none, in a file encrypted
// with a key derived from a master password. The master password and the key live in memory only and
// are dropped after an idle time. Saved passwords are read by the server; they never go back to the
// browser.
package saved

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"

	"github.com/zalando/go-keyring"
)

// Service is the keychain service name of pgp's items.
const Service = "palamar-pgp"

// Store kinds and the modes that pick one.
const (
	KindKeychain = "keychain"
	KindFile     = "file"
	ModeAuto     = "auto"
)

// DefaultIdle is how long an unlocked file stays unlocked without use.
const DefaultIdle = 15 * time.Minute

const (
	indexName = "saved-%s.json" // per store kind, so switching stores never lists the other's names
	fileName  = "passwords.enc"
	probeUser = "probe"
)

var (
	// ErrNotFound: nothing is saved under the key.
	ErrNotFound = errors.New("no saved password")
	// ErrLocked: the encrypted file needs the master password first.
	ErrLocked = errors.New("the saved passwords are locked: unlock them with the master password")
)

// Backend is a keychain: the OS one (Keyring) or a fake in tests. Get returns ErrNotFound for a missing item.
type Backend interface {
	Set(service, user, password string) error
	Get(service, user string) (string, error)
	Delete(service, user string) error
}

// Keyring is the OS keychain through go-keyring (no cgo: /usr/bin/security on macOS, D-Bus on Linux,
// the Credential Manager API on Windows).
type Keyring struct{}

func ringErr(err error) error {
	if errors.Is(err, keyring.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

// Set implements Backend.
func (Keyring) Set(s, u, p string) error { return ringErr(keyring.Set(s, u, p)) }

// Get implements Backend.
func (Keyring) Get(s, u string) (string, error) { v, err := keyring.Get(s, u); return v, ringErr(err) }

// Delete implements Backend.
func (Keyring) Delete(s, u string) error { return ringErr(keyring.Delete(s, u)) }

// KeychainError is a keychain failure other than a missing item: locked, access denied, no keychain.
type KeychainError struct{ Err error }

func (e *KeychainError) Error() string {
	return "the OS keychain is locked, refused access or is not available: " + e.Err.Error()
}

func (e *KeychainError) Unwrap() error { return e.Err }

// Entry is a saved password's description; the password itself is not in it.
type Entry struct {
	Key   string    `json:"key"`
	Env   string    `json:"env"`
	User  string    `json:"user"`
	Host  string    `json:"host"`
	Port  int       `json:"port"`
	Saved time.Time `json:"saved"`
}

// Key names a server's admin password: <env>/<user>@<host>:<port>.
func Key(env, user, host string, port int) string {
	return fmt.Sprintf("%s/%s@%s:%d", env, user, host, port)
}

var keyRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9_@.$-]+@[A-Za-z0-9._:\[\]-]+:[0-9]+$`)

// ValidKey reports whether k looks like a Key.
func ValidKey(k string) bool { return len(k) <= 300 && keyRE.MatchString(k) }

// Options configure a Store.
type Options struct {
	Mode string        // auto (default), keychain or file
	Dir  string        // the index and the encrypted file
	Ring Backend       // the keychain; nil means Keyring
	Idle time.Duration // 0 means DefaultIdle
	KDF  KDF           // zero means DefaultKDF
	Now  func() time.Time
}

// Store is the saved passwords. Its methods are safe for concurrent use.
type Store struct {
	o    Options
	mu   sync.Mutex
	kind string // "" until first use
	note string // why auto picked the file

	sealed  *sealed
	data    map[string]string
	lastUse time.Time
	timer   *time.Timer
}

// New makes a Store; nothing is read until it is used.
func New(o Options) (*Store, error) {
	switch o.Mode {
	case "":
		o.Mode = ModeAuto
	case ModeAuto, KindKeychain, KindFile:
	default:
		return nil, fmt.Errorf("password_store must be auto, keychain or file, not %q", o.Mode)
	}
	if o.Ring == nil {
		o.Ring = Keyring{}
	}
	if o.Idle <= 0 {
		o.Idle = DefaultIdle
	}
	if o.KDF == (KDF{}) {
		o.KDF = DefaultKDF
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Store{o: o}, nil
}

// File is the encrypted file's path.
func (s *Store) File() string { return filepath.Join(s.o.Dir, fileName) }

// index is the list of saved names of the store in use (s.mu held, or the kind already decided).
func (s *Store) index() string { return filepath.Join(s.o.Dir, fmt.Sprintf(indexName, s.kindLocked())) }

// kindLocked decides the store on first use (s.mu held).
func (s *Store) kindLocked() string {
	if s.kind != "" {
		return s.kind
	}
	switch s.o.Mode {
	case KindKeychain, KindFile:
		s.kind = s.o.Mode
	default:
		_, err := s.o.Ring.Get(Service, probeUser)
		if err == nil || errors.Is(err, ErrNotFound) {
			s.kind = KindKeychain
		} else {
			s.kind = KindFile
			s.note = "No OS keychain could be reached (" + err.Error() + "), so passwords go to the encrypted file."
		}
	}
	return s.kind
}

// Status is what the Settings page shows: names, never passwords.
type Status struct {
	Store       string  `json:"store"` // keychain or file
	Mode        string  `json:"mode"`
	Note        string  `json:"note,omitempty"`
	File        string  `json:"file,omitempty"`
	FileExists  bool    `json:"file_exists"`
	Locked      bool    `json:"locked"`
	IdleMinutes int     `json:"idle_minutes"`
	Entries     []Entry `json:"entries"`
	Error       string  `json:"error,omitempty"`
}

// Status describes the store.
func (s *Store) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := Status{Store: s.kindLocked(), Mode: s.o.Mode, Note: s.note, IdleMinutes: int(s.o.Idle / time.Minute), Entries: []Entry{}}
	if st.Store == KindFile {
		s.expireLocked()
		st.File = s.File()
		_, err := os.Stat(st.File)
		st.FileExists = err == nil
		st.Locked = s.sealed == nil
	}
	es, err := s.readIndex()
	if err != nil {
		st.Error = err.Error()
	}
	for _, e := range es {
		st.Entries = append(st.Entries, e)
	}
	sort.Slice(st.Entries, func(i, j int) bool { return st.Entries[i].Key < st.Entries[j].Key })
	return st
}

// Kind is the store in use (decided on first use).
func (s *Store) Kind() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.kindLocked()
}

func (s *Store) readIndex() (map[string]Entry, error) {
	m := map[string]Entry{}
	b, err := os.ReadFile(s.index())
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return m, err
	}
	var list []Entry
	if err := json.Unmarshal(b, &list); err != nil {
		return m, fmt.Errorf("%s is not valid: %v", s.index(), err)
	}
	for _, e := range list {
		m[e.Key] = e
	}
	return m, nil
}

func (s *Store) writeIndex(m map[string]Entry) error {
	if len(m) == 0 {
		if err := os.Remove(s.index()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	list := make([]Entry, 0, len(m))
	for _, e := range m {
		list = append(list, e)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Key < list[j].Key })
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return writePrivate(s.index(), append(b, '\n'))
}

// expireLocked locks the file after the idle time (s.mu held).
func (s *Store) expireLocked() {
	if s.sealed != nil && s.o.Now().Sub(s.lastUse) >= s.o.Idle {
		s.lockLocked()
	}
}

// touchLocked restarts the idle time (s.mu held).
func (s *Store) touchLocked() {
	s.lastUse = s.o.Now()
	if s.timer != nil {
		s.timer.Stop()
	}
	s.timer = time.AfterFunc(s.o.Idle, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.expireLocked()
	})
}

func (s *Store) lockLocked() {
	if s.sealed != nil {
		s.sealed.wipe()
	}
	s.sealed, s.data = nil, nil
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
}

// Lock drops the key of the encrypted file from memory.
func (s *Store) Lock() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lockLocked()
}

// Unlock opens the encrypted file with master, or creates it when there is none yet.
func (s *Store) Unlock(master string) error {
	if master == "" {
		return errors.New("type the master password")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.kindLocked() != KindFile {
		return errors.New("saved passwords are in the OS keychain; there is no master password")
	}
	sl, data, err := openFile(s.File(), master)
	if errors.Is(err, os.ErrNotExist) {
		if len(master) < 8 {
			return errors.New("the master password needs at least 8 characters")
		}
		if sl, err = newSealed(master, s.o.KDF); err != nil {
			return err
		}
		data = map[string]string{}
		if err := sl.write(s.File(), data); err != nil {
			sl.wipe()
			return err
		}
	} else if err != nil {
		return err
	}
	s.lockLocked()
	s.sealed, s.data = sl, data
	s.touchLocked()
	return nil
}

// Get returns the password saved under key.
func (s *Store) Get(key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.kindLocked() == KindKeychain {
		v, err := s.o.Ring.Get(Service, key)
		if errors.Is(err, ErrNotFound) {
			return "", ErrNotFound
		}
		if err != nil {
			return "", &KeychainError{err}
		}
		return v, nil
	}
	s.expireLocked()
	if s.sealed == nil {
		return "", ErrLocked
	}
	s.touchLocked()
	v, ok := s.data[key]
	if !ok {
		return "", ErrNotFound
	}
	return v, nil
}

// Put saves pw for e (e.Key is filled from its fields).
func (s *Store) Put(e Entry, pw string) error {
	e.Key = Key(e.Env, e.User, e.Host, e.Port)
	if !ValidKey(e.Key) {
		return fmt.Errorf("cannot save a password under %q", e.Key)
	}
	if pw == "" {
		return errors.New("the password is empty")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	idx, err := s.readIndex()
	if err != nil {
		idx = map[string]Entry{}
	}
	if s.kindLocked() == KindKeychain {
		if err := s.o.Ring.Set(Service, e.Key, pw); err != nil {
			return &KeychainError{err}
		}
	} else {
		s.expireLocked()
		if s.sealed == nil {
			return ErrLocked
		}
		next := make(map[string]string, len(s.data)+1)
		for k, v := range s.data {
			next[k] = v
		}
		next[e.Key] = pw
		if err := s.sealed.write(s.File(), next); err != nil {
			return err
		}
		s.data = next
		s.touchLocked()
	}
	e.Saved = s.o.Now().UTC().Truncate(time.Second)
	idx[e.Key] = e
	return s.writeIndex(idx)
}

// Delete removes the password saved under key.
func (s *Store) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx, _ := s.readIndex()
	if s.kindLocked() == KindKeychain {
		if err := s.o.Ring.Delete(Service, key); err != nil && !errors.Is(err, ErrNotFound) {
			return &KeychainError{err}
		}
	} else {
		s.expireLocked()
		if s.sealed == nil {
			return ErrLocked
		}
		if _, ok := s.data[key]; ok {
			next := make(map[string]string, len(s.data))
			for k, v := range s.data {
				if k != key {
					next[k] = v
				}
			}
			if err := s.sealed.write(s.File(), next); err != nil {
				return err
			}
			s.data = next
		}
		s.touchLocked()
	}
	delete(idx, key)
	return s.writeIndex(idx)
}

// DeleteAll removes every saved password. The encrypted file is deleted whole, so this needs no master
// password (the way out when it is forgotten).
func (s *Store) DeleteAll() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx, _ := s.readIndex()
	if s.kindLocked() == KindKeychain {
		for k := range idx {
			if err := s.o.Ring.Delete(Service, k); err != nil && !errors.Is(err, ErrNotFound) {
				return &KeychainError{err}
			}
			delete(idx, k)
		}
	} else {
		s.lockLocked()
		if err := os.Remove(s.File()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		idx = nil
	}
	return s.writeIndex(idx)
}
