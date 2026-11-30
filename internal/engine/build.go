package engine

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// ---- build: through a helper container (M21B) ------------------------------------------
//
// Moorage's image is FROM scratch: no docker CLI and no buildx, which the compose library
// hands builds to. When Moorage runs in a container, a stack with build: is built by a
// short-lived container of the official docker CLI image, which has both. It shares
// Moorage's mounts (the engine socket and the stacks folder at the same path) and network
// (DOCKER_HOST, e.g. a socket proxy), runs `docker compose build`, and its output is the
// operation's output. compose up then finds the images and only starts them.

// BuildHelperImage is pulled at the first build.
const BuildHelperImage = "docker:27-cli"

// RoleBuild marks the build helper, so discovery and stats ignore it.
const RoleBuild = "build"

// buildServices are the services of project with a build: section, sorted.
func buildServices(project *types.Project) []string {
	var out []string
	for n, sc := range project.Services {
		if sc.Build != nil {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// buildArgs is the docker command the helper runs.
func buildArgs(name, dir, file string, envFile bool) []string {
	args := []string{"docker", "compose", "-p", name, "--project-directory", dir, "-f", file}
	if envFile {
		args = append(args, "--env-file", filepath.Join(dir, ".env"))
	}
	return append(args, "build")
}

// buildInHelper builds the stack's images. handled=false means there is no container to
// share (a native install): the compose library builds as before.
func (e *Engine) buildInHelper(ctx context.Context, op io.Writer, name, dir, file string, services []string) (handled bool, err error) {
	own := e.ownContainerID(ctx)
	if own == "" {
		return false, nil
	}
	fmt.Fprintf(op, "Building %v in a helper container (%s)…\n", services, BuildHelperImage)
	if _, err := e.api.ImageInspect(ctx, BuildHelperImage); err != nil {
		fmt.Fprintf(op, "Pulling %s for the build (only the first time)…\n", BuildHelperImage)
		rc, err := e.api.ImagePull(ctx, BuildHelperImage, client.ImagePullOptions{})
		if err != nil {
			return true, fmt.Errorf("pull %s: %w", BuildHelperImage, err)
		}
		_, err = io.Copy(io.Discard, rc)
		rc.Close()
		if err != nil {
			return true, fmt.Errorf("pull %s: %w", BuildHelperImage, err)
		}
	}
	_, envErr := os.Stat(filepath.Join(dir, ".env"))
	var env []string
	if h := os.Getenv("DOCKER_HOST"); h != "" {
		env = append(env, "DOCKER_HOST="+h)
	}
	created, err := e.api.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: &container.Config{
			Image:      BuildHelperImage,
			Cmd:        buildArgs(name, dir, file, envErr == nil),
			WorkingDir: dir,
			Env:        env,
			User:       "0:0",
			Labels:     map[string]string{LabelRole: RoleBuild},
		},
		HostConfig: &container.HostConfig{
			VolumesFrom: []string{own + ":ro"},
			NetworkMode: container.NetworkMode("container:" + own),
		},
	})
	if err != nil {
		return true, fmt.Errorf("create the build helper: %w", err)
	}
	id := created.ID
	defer func() {
		_, _ = e.api.ContainerRemove(context.Background(), id, client.ContainerRemoveOptions{Force: true})
	}()
	if _, err := e.api.ContainerStart(ctx, id, client.ContainerStartOptions{}); err != nil {
		return true, fmt.Errorf("start the build helper: %w", err)
	}
	// the build output is the operation's output, live; the stream ends when the helper does
	logsDone := make(chan struct{})
	if rc, err := e.api.ContainerLogs(ctx, id, client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true, Follow: true}); err == nil {
		go func() {
			defer close(logsDone)
			defer rc.Close()
			_, _ = copyDockerLog(op, rc)
		}()
	} else {
		close(logsDone)
	}
	wait := e.api.ContainerWait(ctx, id, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})
	select {
	case err := <-wait.Error:
		return true, fmt.Errorf("build helper: %w", err)
	case res := <-wait.Result:
		<-logsDone
		if res.StatusCode != 0 {
			return true, fmt.Errorf("the build failed (exit %d), see the output above", res.StatusCode)
		}
	case <-ctx.Done():
		return true, ctx.Err()
	}
	fmt.Fprintln(op, "✓ build finished")
	return true, nil
}

// copyDockerLog copies a multiplexed log stream (8-byte frame headers) to w.
func copyDockerLog(w io.Writer, r io.Reader) (int64, error) {
	var n int64
	hdr := make([]byte, 8)
	for {
		if _, err := io.ReadFull(r, hdr); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				return n, nil
			}
			return n, err
		}
		size := int64(hdr[4])<<24 | int64(hdr[5])<<16 | int64(hdr[6])<<8 | int64(hdr[7])
		m, err := io.CopyN(w, r, size)
		n += m
		if err != nil {
			return n, err
		}
	}
}

// SuggestComposeFromDockerfile generates a starter compose.yaml with `build: .`
// and ports parsed from EXPOSE instructions in the Dockerfile.
func SuggestComposeFromDockerfile(serviceName, dockerfileContent string) string {
	return SuggestComposeFromDockerfileContext(serviceName, ".", dockerfileContent)
}

// SuggestComposeFromDockerfileContext generates a starter compose.yaml with the given
// build context (e.g. `.` or `<git-url>#<branch>`) and ports from EXPOSE.
func SuggestComposeFromDockerfileContext(serviceName, buildContext, dockerfileContent string) string {
	svc := sanitizeComposeServiceName(serviceName)
	ctx := strings.TrimSpace(buildContext)
	if ctx == "" {
		ctx = "."
	}
	ports := extractExposedPorts(dockerfileContent)
	var b strings.Builder
	b.WriteString("services:\n")
	fmt.Fprintf(&b, "  %s:\n", svc)
	fmt.Fprintf(&b, "    build: %s\n", ctx)
	b.WriteString("    restart: unless-stopped\n")
	if len(ports) > 0 {
		b.WriteString("    ports:\n")
		for _, p := range ports {
			fmt.Fprintf(&b, "      - \"%d:%d\"\n", p, p)
		}
	}
	return b.String()
}

func sanitizeComposeServiceName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return "app"
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-_")
	if out == "" {
		return "app"
	}
	return out
}

// extractExposedPorts scans Dockerfile lines (handling trailing `\` continuations)
// for numeric EXPOSE ports, returning unique valid ports in declaration order.
func extractExposedPorts(dockerfile string) []int {
	lines := strings.Split(strings.ReplaceAll(dockerfile, "\r\n", "\n"), "\n")
	var merged []string
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		for strings.HasSuffix(line, `\`) && i+1 < len(lines) {
			i++
			next := strings.TrimSpace(lines[i])
			if strings.HasPrefix(next, "#") {
				continue
			}
			line = strings.TrimSpace(strings.TrimSuffix(line, `\`)) + " " + next
		}
		merged = append(merged, line)
	}
	seen := make(map[int]bool)
	var ports []int
	for _, line := range merged {
		fields := strings.Fields(line)
		if len(fields) < 2 || !strings.EqualFold(fields[0], "EXPOSE") {
			continue
		}
		for _, tok := range fields[1:] {
			tok = strings.TrimSuffix(strings.TrimSuffix(strings.ToLower(tok), "/tcp"), "/udp")
			p, err := strconv.Atoi(tok)
			if err != nil || p < 1 || p > 65535 || seen[p] {
				continue
			}
			seen[p] = true
			ports = append(ports, p)
			if len(ports) >= 8 {
				return ports
			}
		}
	}
	return ports
}

func podmanBuildUnsupportedErr(bs []string) error {
	return ValidationError{fmt.Sprintf("compose build: (%s) requires Docker (uses the %s buildx helper) and is not supported on Podman. Build the image externally with `podman build` and reference it via image: instead.", strings.Join(bs, ", "), BuildHelperImage)}
}
