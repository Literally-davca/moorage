package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/docker/compose/v5/pkg/compose"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"

	"moorage/internal/stacksnap"
)

// ---- database-aware snapshots ---------------------------------------------------------
//
// A service running an official postgres, mysql or mariadb image is not copied as files:
// Moorage runs the engine's own dump tool inside the running container (nothing is
// paused) and stores the SQL as the part "dumps/<service>". The service's data volume goes
// into the snapshot as an empty part, so a restore clears it, starts the database alone,
// waits until it answers on TCP (the entrypoint's temporary server doesn't listen there),
// and imports the dump. The scripts read the container's own environment, so Moorage never
// handles the database password.

type dbEngine struct {
	Name     string
	DataDirs []string // mount targets that hold the data
	Dump     string
	Import   string
	Ready    string
}

const mysqlEnv = `export MYSQL_PWD="${MARIADB_ROOT_PASSWORD:-$MYSQL_ROOT_PASSWORD}"; `

var dbEngines = map[string]dbEngine{
	"postgres": {
		Name:     "postgres",
		DataDirs: []string{"/var/lib/postgresql/data", "/var/lib/postgresql"},
		Dump:     `exec pg_dumpall --clean --if-exists -U "${POSTGRES_USER:-postgres}"`,
		Import:   `exec psql -q -U "${POSTGRES_USER:-postgres}" -d postgres -v ON_ERROR_STOP=0`,
		Ready:    `exec pg_isready -q -h 127.0.0.1 -U "${POSTGRES_USER:-postgres}"`,
	},
	"mysql": {
		Name:     "mysql",
		DataDirs: []string{"/var/lib/mysql"},
		Dump:     mysqlEnv + `D=$(command -v mariadb-dump || command -v mysqldump) || exit 127; exec "$D" -uroot -h127.0.0.1 --all-databases --single-transaction --routines --events --triggers`,
		Import:   mysqlEnv + `C=$(command -v mariadb || command -v mysql) || exit 127; exec "$C" -uroot -h127.0.0.1`,
		Ready:    mysqlEnv + `A=$(command -v mariadb-admin || command -v mysqladmin) || exit 127; exec "$A" ping -uroot -h127.0.0.1 --silent`,
	},
}

func init() {
	dbEngines["mariadb"] = func() dbEngine { e := dbEngines["mysql"]; e.Name = "mariadb"; return e }()
}

// dbEngineForImage names the engine of an official-layout image ("" = not a known database).
func dbEngineForImage(ref string) string {
	if i := strings.IndexByte(ref, '@'); i >= 0 {
		ref = ref[:i]
	}
	if i := strings.LastIndexByte(ref, ':'); i > strings.LastIndexByte(ref, '/') {
		ref = ref[:i]
	}
	ref = strings.ToLower(ref)
	for _, p := range []string{"docker.io/", "index.docker.io/", "library/"} {
		ref = strings.TrimPrefix(ref, p)
	}
	switch ref {
	case "postgres", "postgis/postgis":
		return "postgres"
	case "mysql":
		return "mysql"
	case "mariadb":
		return "mariadb"
	}
	return ""
}

// markDumped sets Dump on the sources a dump replaces: a service with a running container
// of a known database image and a mount at the engine's data directory that no other
// service shares.
func markDumped(srcs []SnapshotSource, containers []Container) {
	engines := map[string]string{}
	for _, c := range containers {
		if c.State == "running" {
			if en := dbEngineForImage(c.Image); en != "" {
				engines[c.Service] = en
			}
		}
	}
	for i := range srcs {
		en, ok := engines[srcs[i].Service]
		if !ok || len(srcs[i].Users) > 0 {
			continue
		}
		for _, d := range dbEngines[en].DataDirs {
			if srcs[i].Target == d {
				srcs[i].Dump = en
			}
		}
	}
}

// dumpedServices lists service -> engine for the sources that will be dumped.
func dumpedServices(srcs []SnapshotSource, extra map[string]bool) map[string]string {
	out := map[string]string{}
	for _, s := range srcs {
		if s.Dump != "" && (!s.External || extra[filepath.Clean(s.Source)]) {
			out[s.Service] = s.Dump
		}
	}
	return out
}

// dumpDatabases writes dir/<service>/dump.sql for every dumped service. A failing dump
// fails the snapshot: copying the live files instead could give a snapshot that won't load.
func (e *Engine) dumpDatabases(ctx context.Context, op io.Writer, containers []Container, services map[string]string, dir string) ([]stacksnap.Part, map[string]string, error) {
	dirs := map[string]string{}
	var parts []stacksnap.Part
	names := make([]string, 0, len(services))
	for svc := range services {
		names = append(names, svc)
	}
	sort.Strings(names)
	for _, svc := range names {
		en := services[svc]
		var id, image string
		for _, c := range containers {
			if c.Service == svc && c.State == "running" {
				id, image = c.ID, c.Image
				break
			}
		}
		if id == "" {
			return nil, nil, fmt.Errorf("the %s container of %s stopped before its dump", en, svc)
		}
		sdir := filepath.Join(dir, svc)
		if err := os.MkdirAll(sdir, 0o700); err != nil {
			return nil, nil, err
		}
		f, err := os.OpenFile(filepath.Join(sdir, "dump.sql"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return nil, nil, err
		}
		fmt.Fprintf(op, "Dumping %s (%s, %s)…\n", svc, en, image)
		stderr, err := e.execPipe(ctx, id, dbEngines[en].Dump, nil, f)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return nil, nil, fmt.Errorf("dump of %s: %w%s", svc, err, tailText(stderr))
		}
		dirs["dumps/"+svc] = sdir
		parts = append(parts, stacksnap.Part{Name: "dumps/" + svc, Kind: stacksnap.PartDump, Source: image, Service: svc, Engine: en})
	}
	return parts, dirs, nil
}

func tailText(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	return ": " + s
}

// execPipe runs a shell script in a container, feeding stdin (may be nil) and streaming
// stdout to out. The error carries the exit code; stderr (first 4 KiB) is returned.
func (e *Engine) execPipe(ctx context.Context, containerID, script string, stdin io.Reader, out io.Writer) (string, error) {
	created, err := e.api.ExecCreate(ctx, containerID, client.ExecCreateOptions{
		AttachStdin:  stdin != nil,
		AttachStdout: true,
		AttachStderr: true,
		Cmd:          []string{"/bin/sh", "-c", script},
	})
	if err != nil {
		return "", err
	}
	attached, err := e.api.ExecAttach(ctx, created.ID, client.ExecAttachOptions{})
	if err != nil {
		return "", err
	}
	defer attached.Close()
	if stdin != nil {
		go func() {
			_, _ = io.Copy(attached.Conn, stdin)
			if cw, ok := attached.Conn.(interface{ CloseWrite() error }); ok {
				_ = cw.CloseWrite()
			}
		}()
	}
	eb := limitedWriter{max: 4096}
	_, copyErr := stdcopy.StdCopy(out, &eb, attached.Reader)
	if copyErr != nil && !errors.Is(copyErr, io.EOF) && ctx.Err() == nil {
		return eb.String(), copyErr
	}
	for {
		res, ierr := e.api.ExecInspect(ctx, created.ID, client.ExecInspectOptions{})
		if ierr != nil {
			return eb.String(), ierr
		}
		if !res.Running {
			if res.ExitCode != 0 {
				return eb.String(), fmt.Errorf("exited with code %d", res.ExitCode)
			}
			return eb.String(), nil
		}
		select {
		case <-ctx.Done():
			return eb.String(), ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// importDumps restores every dumps/<service> part of the snapshot: the database starts
// alone on its emptied volume, answers on TCP, and takes the dump. The rest of the stack
// starts afterwards (the caller's `up`).
func (e *Engine) importDumps(ctx context.Context, op io.Writer, stack, dir, cf, file string, m stacksnap.Manifest) error {
	for _, p := range m.Parts {
		if p.Kind != stacksnap.PartDump {
			continue
		}
		en, ok := dbEngines[p.Engine]
		if !ok {
			return fmt.Errorf("the snapshot's dump of %s is from an engine this Moorage doesn't know (%q)", p.Service, p.Engine)
		}
		if cur := e.serviceImage(ctx, dir, cf, stack, p.Service); cur != "" && dbEngineForImage(cur) != p.Engine {
			return fmt.Errorf("%s now runs %s, but the snapshot holds a %s dump: restore refused", p.Service, cur, p.Engine)
		} else if cur != "" && cur != p.Source {
			fmt.Fprintf(op, "Note: the dump was made with %s, the stack now uses %s\n", p.Source, cur)
		}
		fmt.Fprintf(op, "Starting %s alone to import its dump…\n", p.Service)
		if err := e.upServices(ctx, op, stack, dir, cf, []string{p.Service}); err != nil {
			return fmt.Errorf("start %s: %w", p.Service, err)
		}
		id, err := e.waitDatabase(ctx, stack, p.Service, en)
		if err != nil {
			return err
		}
		tmp, err := os.MkdirTemp(filepath.Dir(file), ".db-restore-")
		if err != nil {
			return err
		}
		err = e.importOne(ctx, op, id, en, file, p, tmp)
		os.RemoveAll(tmp)
		if err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) importOne(ctx context.Context, op io.Writer, id string, en dbEngine, file string, p stacksnap.Part, tmp string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	err = stacksnap.Extract(f, map[string]string{p.Name: tmp})
	f.Close()
	if err != nil {
		return fmt.Errorf("read the dump of %s: %w", p.Service, err)
	}
	dump, err := os.Open(filepath.Join(tmp, "dump.sql"))
	if err != nil {
		return fmt.Errorf("the snapshot has no dump file for %s", p.Service)
	}
	defer dump.Close()
	fmt.Fprintf(op, "Importing the dump into %s…\n", p.Service)
	stderr, err := e.execPipe(ctx, id, en.Import, dump, io.Discard)
	if err != nil {
		return fmt.Errorf("import into %s: %w%s", p.Service, err, tailText(stderr))
	}
	// ON_ERROR_STOP is off on purpose: a fresh cluster already has the default role and
	// database, which a dump with --clean tries to drop. Real errors are still shown.
	if n := countErrorLines(stderr); n > 0 {
		fmt.Fprintf(op, "The import printed %d error lines (existing default roles and databases are normal):\n%s\n", n, strings.TrimSpace(stderr))
	}
	return nil
}

func countErrorLines(s string) int {
	n := 0
	for _, l := range strings.Split(s, "\n") {
		if strings.Contains(l, "ERROR") {
			n++
		}
	}
	return n
}

// waitDatabase waits up to 3 minutes for the engine to answer on TCP and returns the
// container id.
func (e *Engine) waitDatabase(ctx context.Context, stack, service string, en dbEngine) (string, error) {
	until := time.Now().Add(3 * time.Minute)
	for time.Now().Before(until) {
		byProj, _, err := e.projectContainers(ctx, stack)
		if err == nil {
			for _, c := range byProj[stack] {
				if c.Service == service && c.State == "running" {
					if _, err := e.execPipe(ctx, c.ID, en.Ready, nil, io.Discard); err == nil {
						return c.ID, nil
					}
				}
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
	return "", fmt.Errorf("%s didn't answer within 3 minutes", service)
}

func (e *Engine) loadComposeProject(ctx context.Context, name, dir, file string) (api.Compose, *types.Project, error) {
	svc, err := compose.NewComposeService(e.cli)
	if err != nil {
		return nil, nil, err
	}
	load := api.ProjectLoadOptions{ProjectName: name, ConfigPaths: []string{file}, WorkingDir: dir}
	if _, err := os.Stat(filepath.Join(dir, ".env")); err == nil {
		load.EnvFiles = []string{filepath.Join(dir, ".env")}
	}
	p, err := svc.LoadProject(ctx, load)
	return svc, p, err
}

// serviceImage is the image the compose file gives a service ("" when unknown).
func (e *Engine) serviceImage(ctx context.Context, dir, file, name, service string) string {
	_, p, err := e.loadComposeProject(ctx, name, dir, file)
	if err != nil {
		return ""
	}
	if sc, ok := p.Services[service]; ok {
		return sc.Image
	}
	return ""
}

// upServices starts only the named services (and what they depend on).
func (e *Engine) upServices(ctx context.Context, op io.Writer, name, dir, file string, services []string) error {
	svc, err := compose.NewComposeService(e.cli, compose.WithStreams(op, op, nil), compose.WithPrompt(compose.AlwaysOkPrompt()))
	if err != nil {
		return err
	}
	load := api.ProjectLoadOptions{ProjectName: name, ConfigPaths: []string{file}, WorkingDir: dir}
	if _, err := os.Stat(filepath.Join(dir, ".env")); err == nil {
		load.EnvFiles = []string{filepath.Join(dir, ".env")}
	}
	project, err := svc.LoadProject(ctx, load)
	if err != nil {
		return err
	}
	return svc.Up(ctx, project, api.UpOptions{
		Create: api.CreateOptions{Services: services},
		Start:  api.StartOptions{Project: project, Services: services},
	})
}
