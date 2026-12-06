package engine

import "testing"

func TestDBEngineForImage(t *testing.T) {
	for ref, want := range map[string]string{
		"postgres":                          "postgres",
		"postgres:16-alpine":                "postgres",
		"docker.io/library/postgres:17":     "postgres",
		"postgis/postgis:16-3.4":            "postgres",
		"mysql:8":                           "mysql",
		"mariadb@sha256:abc":                "mariadb",
		"registry.example.com:5000/mariadb": "",
		"bitnami/postgresql:16":             "",
		"linuxserver/mariadb":               "",
		"redis:7":                           "",
		"myorg/postgres-exporter:1":         "",
	} {
		if got := dbEngineForImage(ref); got != want {
			t.Errorf("%s -> %q, want %q", ref, got, want)
		}
	}
}

func TestMarkDumped(t *testing.T) {
	srcs := []SnapshotSource{
		{Kind: "volume", Source: "pg", Target: "/var/lib/postgresql/data", Service: "db"},
		{Kind: "volume", Source: "pgshared", Target: "/var/lib/postgresql/data", Service: "db2", Users: []string{"other"}},
		{Kind: "volume", Source: "uploads", Target: "/uploads", Service: "db"},
		{Kind: "bind", Source: "/srv/my", Target: "/var/lib/mysql", Service: "mysql"},
		{Kind: "volume", Source: "stopped", Target: "/var/lib/mysql", Service: "off"},
	}
	cs := []Container{
		{Service: "db", Image: "postgres:16", State: "running"},
		{Service: "db2", Image: "postgres:16", State: "running"},
		{Service: "mysql", Image: "mariadb:11", State: "running"},
		{Service: "off", Image: "mysql:8", State: "exited"},
	}
	markDumped(srcs, cs)
	want := []string{"postgres", "", "", "mariadb", ""}
	for i, s := range srcs {
		if s.Dump != want[i] {
			t.Errorf("source %d (%s) dump = %q, want %q", i, s.Source, s.Dump, want[i])
		}
	}
	got := dumpedServices(srcs, nil)
	if len(got) != 2 || got["db"] != "postgres" || got["mysql"] != "mariadb" {
		t.Errorf("dumped services = %v", got)
	}
}

func TestCountErrorLines(t *testing.T) {
	if n := countErrorLines("ERROR:  role \"x\" already exists\nNOTICE: skipped\nERROR: boom\n"); n != 2 {
		t.Fatalf("n = %d", n)
	}
}
