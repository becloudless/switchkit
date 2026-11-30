package exporter

import (
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config is the configuration file (YAML).
type Config struct {
	DefaultUsername string   `yaml:"default_username"`
	DefaultPassword string   `yaml:"default_password"`
	Targets         []Target `yaml:"targets"`
}

// Target is one switch.
type Target struct {
	// Address is the host, or the base URL of the web UI of the switch. It is
	// the value of the `target` label.
	Address  string `yaml:"address"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	// Board forces the board id when the detection must not be used.
	Board string `yaml:"board"`
}

// URL is the base URL of the web UI (http when no scheme is given).
func (t Target) URL() string {
	if strings.Contains(t.Address, "://") {
		return t.Address
	}
	return "http://" + t.Address
}

// LoadConfig reads and checks the configuration file.
func LoadConfig(file string) (*Config, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("reading config %q: %w", file, err)
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parsing config %q: %w", file, err)
	}
	seen := map[string]bool{}
	for i := range cfg.Targets {
		t := &cfg.Targets[i]
		if t.Address == "" {
			return nil, fmt.Errorf("config %q: target %d has no address", file, i)
		}
		if seen[t.Address] {
			return nil, fmt.Errorf("config %q: target %q is listed twice", file, t.Address)
		}
		seen[t.Address] = true
		if t.Username == "" {
			t.Username = cfg.DefaultUsername
		}
		if t.Password == "" {
			t.Password = cfg.DefaultPassword
		}
	}
	return &cfg, nil
}

// Find returns the configured target with this address.
func (c *Config) Find(address string) (Target, bool) {
	for _, t := range c.Targets {
		if t.Address == address {
			return t, true
		}
	}
	return Target{}, false
}
