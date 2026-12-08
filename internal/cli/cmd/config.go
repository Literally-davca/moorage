package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"moorage/internal/cli/tui"
)

// Profiles of remote hubs. Flags and MOORAGE_* variables always win over them.
type cliConfig struct {
	Current  string                `json:"current,omitempty"`
	Profiles map[string]cliProfile `json:"profiles,omitempty"`
	TUI      *tui.Config           `json:"tui,omitempty"`
}

type cliProfile struct {
	URL      string `json:"url"`
	Token    string `json:"token,omitempty"`
	TokenEnv string `json:"tokenEnv,omitempty"` // name of the variable that holds the token
}

func configPath() (string, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "moorage", "config.json"), nil
}

// loadConfig returns an empty configuration when there is no file.
func loadConfig() (cliConfig, string, error) {
	var cfg cliConfig
	path, err := configPath()
	if err != nil {
		return cfg, "", err
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, path, nil
	}
	if err != nil {
		return cfg, path, err
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cliConfig{}, path, fmt.Errorf("%s is broken (%v): fix or delete it", path, err)
	}
	if st, err := os.Stat(path); err == nil && runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		fmt.Fprintf(os.Stderr, "warning: %s can be read by other users; run: chmod 600 %s\n", path, path)
	}
	return cfg, path, nil
}

func saveConfig(path string, cfg cliConfig) error {
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	// CreateTemp makes the file 0600
	f, err := os.CreateTemp(filepath.Dir(path), "config-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(append(raw, '\n'))
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// remote is the URL and token to connect with: flags, then environment (both
// left to the client), then the profile.
func (o *rootOpts) remote() (string, string, error) {
	cfg, _, err := loadConfig()
	if err != nil {
		if o.profile != "" {
			return "", "", err
		}
		fmt.Fprintln(os.Stderr, "warning:", err)
		return o.url, o.token, nil
	}
	name := o.profile
	if name == "" {
		name = cfg.Current
	}
	if name == "" {
		return o.url, o.token, nil
	}
	p, ok := cfg.Profiles[name]
	if !ok {
		return "", "", fmt.Errorf("no profile %q: see `moorage config list`", name)
	}
	elsewhere := o.url != "" || o.socket != "" || o.dataDir != "" || os.Getenv("MOORAGE_URL") != "" || os.Getenv("MOORAGE_SOCKET") != ""
	if elsewhere {
		// the profile's token must never go to another address
		given := strings.TrimRight(o.url, "/")
		if given == "" {
			given = strings.TrimRight(os.Getenv("MOORAGE_URL"), "/")
		}
		if given != p.URL {
			if o.profile != "" {
				fmt.Fprintf(os.Stderr, "warning: a flag or MOORAGE_* variable overrides profile %q\n", name)
			}
			return o.url, o.token, nil
		}
	}
	token := o.token
	if token == "" && os.Getenv("MOORAGE_TOKEN") == "" {
		token = p.Token
		if p.TokenEnv != "" {
			if token = os.Getenv(p.TokenEnv); token == "" {
				return "", "", fmt.Errorf("profile %q reads its token from %s, which is empty", name, p.TokenEnv)
			}
		}
	}
	u := o.url
	if !elsewhere {
		u = p.URL
	}
	return u, token, nil
}

func newConfigCmd(opts *rootOpts) *cobra.Command {
	root := &cobra.Command{Use: "config", Short: "Profiles of remote Moorage hubs (url and token)"}

	var tokenEnv string
	add := &cobra.Command{
		Use:   "add <name> --url <url> (--token <token> | --token-env <VARIABLE>)",
		Short: "Add or replace a profile; the first one becomes current",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			addr := strings.TrimRight(opts.url, "/")
			u, err := url.Parse(addr)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return errors.New("--url must be an http:// or https:// address")
			}
			if (opts.token == "") == (tokenEnv == "") {
				return errors.New("pass exactly one of --token and --token-env")
			}
			cfg, path, err := loadConfig()
			if err != nil {
				return err
			}
			if cfg.Profiles == nil {
				cfg.Profiles = map[string]cliProfile{}
			}
			cfg.Profiles[args[0]] = cliProfile{URL: addr, Token: opts.token, TokenEnv: tokenEnv}
			if cfg.Current == "" {
				cfg.Current = args[0]
			}
			if err := saveConfig(path, cfg); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Saved profile %s to %s\n", args[0], path)
			return nil
		},
	}
	add.Flags().StringVar(&tokenEnv, "token-env", "", "name of an environment variable holding the token (nothing secret is written)")

	names := func(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		cfg, _, err := loadConfig()
		if err != nil || len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return slices.Sorted(maps.Keys(cfg.Profiles)), cobra.ShellCompDirectiveNoFileComp
	}
	change := func(use, short string, apply func(*cliConfig, string)) *cobra.Command {
		return &cobra.Command{
			Use:               use + " <name>",
			Short:             short,
			Args:              cobra.ExactArgs(1),
			ValidArgsFunction: names,
			RunE: func(_ *cobra.Command, args []string) error {
				cfg, path, err := loadConfig()
				if err != nil {
					return err
				}
				if _, ok := cfg.Profiles[args[0]]; !ok {
					return fmt.Errorf("no profile %q", args[0])
				}
				apply(&cfg, args[0])
				return saveConfig(path, cfg)
			},
		}
	}

	root.AddCommand(
		add,
		change("use", "Make a profile current", func(c *cliConfig, name string) { c.Current = name }),
		change("remove", "Delete a profile", func(c *cliConfig, name string) {
			delete(c.Profiles, name)
			if c.Current == name {
				c.Current = ""
			}
		}),
		&cobra.Command{
			Use:   "list",
			Short: "List profiles (tokens are never printed)",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				cfg, _, err := loadConfig()
				if err != nil {
					return err
				}
				w := newTab(cmd.OutOrStdout())
				fmt.Fprintln(w, "CURRENT\tNAME\tURL\tTOKEN")
				for _, name := range slices.Sorted(maps.Keys(cfg.Profiles)) {
					p, mark, auth := cfg.Profiles[name], "", "stored"
					if name == cfg.Current {
						mark = "*"
					}
					if p.TokenEnv != "" {
						auth = "$" + p.TokenEnv
					}
					fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", mark, name, p.URL, auth)
				}
				return w.Flush()
			},
		},
	)
	return root
}
