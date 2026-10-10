package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gitlab.com/koushamad/tuikit/account"
	"gitlab.com/koushamad/tuikit/fsx"
)

// The config file: ~/.config/contui/config, "key = value" lines. Accounts
// are tuikit's, shared with caltui and mailtui.

type Config struct {
	Accounts       []Account
	SortByLast     bool   // sort the list by last name (else first)
	DefaultAccount string // where new contacts go
}

var configKeys = map[string]string{
	"sort":            "last or first: the name the list sorts by",
	"default_account": "where new contacts go: icloud, google or an address",
}

func configDir() string  { return fsx.ConfigDir("contui") }
func configPath() string { return filepath.Join(configDir(), "config") }

func loadConfig() (Config, error) {
	cfg := Config{SortByLast: true}
	list, _, err := account.Load()
	if err != nil {
		return cfg, err
	}
	cfg.Accounts = list
	f, err := os.Open(configPath())
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, _ := strings.Cut(line, "=")
		if err := cfg.set(strings.TrimSpace(k), strings.TrimSpace(v)); err != nil {
			return cfg, fmt.Errorf("%s line %d: %v", configPath(), n, err)
		}
	}
	return cfg, sc.Err()
}

func (c *Config) set(key, val string) error {
	switch key {
	case "sort":
		switch strings.ToLower(val) {
		case "last", "":
			c.SortByLast = true
		case "first":
			c.SortByLast = false
		default:
			return fmt.Errorf("sort is last or first, not %q", val)
		}
	case "default_account":
		c.DefaultAccount = val
	default:
		return fmt.Errorf("unknown setting %q", key)
	}
	return nil
}

// setConfigValue changes one value in the file (or adds it); "" removes it.
func setConfigValue(key, val string) error {
	if _, ok := configKeys[key]; !ok {
		return fmt.Errorf("unknown setting %q", key)
	}
	probe := Config{}
	if err := probe.set(key, val); err != nil {
		return err
	}
	data, _ := os.ReadFile(configPath())
	var out []string
	for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		if k, _, ok := strings.Cut(line, "="); ok && strings.TrimSpace(k) == key {
			continue
		}
		if line != "" {
			out = append(out, line)
		}
	}
	if val != "" {
		out = append(out, key+" = "+val)
	}
	return fsx.WriteFileAtomic(configPath(), []byte(strings.Join(out, "\n")+"\n"), 0o600)
}
