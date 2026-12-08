package cmd

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestProfiles(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, v := range []string{"MOORAGE_URL", "MOORAGE_TOKEN", "MOORAGE_SOCKET"} {
		t.Setenv(v, "")
	}
	run := func(args ...string) string {
		root := newRootCmd("test", ServerHooks{})
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return out.String()
	}
	run("config", "add", "home", "--url", "https://home.example.com/", "--token", "mrg_home")
	run("config", "add", "work", "--url", "https://work.example.com", "--token-env", "WORK_TOKEN")
	if list := run("config", "list"); strings.Contains(list, "mrg_home") || !strings.Contains(list, "$WORK_TOKEN") {
		t.Fatalf("list: %s", list)
	}

	remote := func(o rootOpts) string {
		u, tok, err := o.remote()
		if err != nil {
			return "error"
		}
		return u + " " + tok
	}
	for name, c := range map[string]struct {
		got  rootOpts
		want string
	}{
		"current profile":                 {rootOpts{}, "https://home.example.com mrg_home"},
		"empty variable":                  {rootOpts{profile: "work"}, "error"},
		"unknown profile":                 {rootOpts{profile: "nope"}, "error"},
		"url flag drops profile token":    {rootOpts{url: "https://other.example.com"}, "https://other.example.com "},
		"socket flag ignores the profile": {rootOpts{socket: "/run/m.sock"}, " "},
		"token flag wins":                 {rootOpts{token: "mrg_flag"}, "https://home.example.com mrg_flag"},
	} {
		if got := remote(c.got); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	run("config", "use", "work")
	t.Setenv("WORK_TOKEN", "mrg_work")
	if got := remote(rootOpts{}); got != "https://work.example.com mrg_work" {
		t.Errorf("after use: %q", got)
	}
	run("config", "remove", "work")
	if got := remote(rootOpts{}); got != " " {
		t.Errorf("after removing the current profile: %q", got)
	}

	path, err := configPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := remote(rootOpts{profile: "home"}); got != "error" {
		t.Errorf("broken file with --profile: %q", got)
	}
}
