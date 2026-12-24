// Package config reads the per-tool YAML files in ~/.config/palamar/.
package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// Dir is $PALAMAR_CONFIG_DIR, else $XDG_CONFIG_HOME/palamar, else ~/.config/palamar.
func Dir() string {
	if d := os.Getenv("PALAMAR_CONFIG_DIR"); d != "" {
		return ExpandHome(d)
	}
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(ExpandHome(d), "palamar")
	}
	return filepath.Join(home(), ".config", "palamar")
}

// Path of a tool's config file, e.g. Path("hfm") = ~/.config/palamar/hfm.yaml.
func Path(tool string) string { return filepath.Join(Dir(), tool+".yaml") }

// Load decodes the tool's config into out. A missing file is not an error (found=false).
func Load(tool string, out any) (found bool, err error) {
	return LoadFile(Path(tool), out)
}

// LoadFile decodes path into out. A missing file is not an error (found=false).
func LoadFile(path string, out any) (bool, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := yaml.Unmarshal(data, out); err != nil {
		return true, fmt.Errorf("%s: %w", path, err)
	}
	return true, nil
}

// StateDir is where pid and log files live: $XDG_STATE_HOME/<name> or ~/.local/state/<name>.
func StateDir(name string) string {
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(ExpandHome(d), name)
	}
	return filepath.Join(home(), ".local", "state", name)
}

// ExpandHome expands a leading ~.
func ExpandHome(p string) string {
	if p == "~" {
		return home()
	}
	if strings.HasPrefix(p, "~/") || (runtime.GOOS == "windows" && strings.HasPrefix(p, `~\`)) {
		return filepath.Join(home(), p[2:])
	}
	return p
}

func home() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return h
}

// Raw returns a file and a short hash of it ("" when the file does not exist). Settings pages send the
// hash back with a save, so two editors cannot silently overwrite each other.
func Raw(path string) ([]byte, string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	return data, Hash(data), nil
}

// Hash is the short content hash Raw returns.
func Hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// ErrChanged: the file changed since the page that saves it was loaded.
var ErrChanged = errors.New("file changed")

// SaveYAML writes doc as YAML after header, unless the file's hash is no longer base. The previous file
// is kept as <path>.bak; both are 0600 and the write is atomic.
func SaveYAML(path, header string, doc any, base string) error {
	old, sha, err := Raw(path)
	if err != nil {
		return err
	}
	if sha != base {
		return fmt.Errorf("%s changed since the page was loaded; reload and try again: %w", path, ErrChanged)
	}
	var buf bytes.Buffer
	buf.WriteString(header)
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if old != nil {
		if err := os.WriteFile(path+".bak", old, 0o600); err != nil {
			return err
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Live re-reads a YAML file when it changes (mtime or size), so edits apply without a restart. On a read
// error the last good value is kept and the error is returned.
type Live[T any] struct {
	Path string
	mu   sync.Mutex
	mod  time.Time
	size int64
	ok   bool
	val  T
}

// Get returns the current value and whether the file exists.
func (l *Live[T]) Get() (T, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	info, err := os.Stat(l.Path)
	if err != nil {
		var zero T
		l.val, l.ok, l.mod, l.size = zero, false, time.Time{}, 0
		return zero, false, nil
	}
	if l.ok && info.ModTime().Equal(l.mod) && info.Size() == l.size {
		return l.val, true, nil
	}
	var v T
	if _, err := LoadFile(l.Path, &v); err != nil {
		return l.val, true, err
	}
	l.val, l.ok, l.mod, l.size = v, true, info.ModTime(), info.Size()
	return v, true, nil
}

// Exists reports whether the file exists.
func (l *Live[T]) Exists() bool {
	_, err := os.Stat(l.Path)
	return err == nil
}

// Forget makes the next Get re-read the file.
func (l *Live[T]) Forget() {
	l.mu.Lock()
	l.ok = false
	l.mu.Unlock()
}
