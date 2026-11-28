package engine

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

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
