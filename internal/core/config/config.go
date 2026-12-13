// Package config reads the per-tool YAML files in ~/.config/palamar/.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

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
	if strings.HasPrefix(p, "~/") {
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
