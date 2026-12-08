package api

import (
	"context"
	"strings"
	"testing"
)

const splitCompose = `name: shop
services:
  web:
    image: nginx
    # the shop front
    environment:
      DATABASE_URL: postgres://u:${DB_PASSWORD}@db:5432/shop
      -_unused: ""
    depends_on: [db, worker]
    volumes:
      - uploads:/uploads
    networks: [front, back]
  worker:
    image: busybox
    volumes:
      - uploads:/uploads
  db:
    image: postgres:17
    environment:
      - POSTGRES_PASSWORD=${DB_PASSWORD}
    volumes:
      - pg:/var/lib/postgresql/data
    networks: [back]
volumes:
  uploads:
  pg:
networks:
  front:
  back:
    internal: true
`

const splitDotEnv = "DB_PASSWORD=s3cret\nADMIN_TOKEN=keep-me-here\n"

func TestSplitStack(t *testing.T) {
	compose := strings.Replace(splitCompose, "      - _unused: \"\"\n", "", 1)
	ctx := context.Background()

	r, err := splitStack(ctx, "shop", compose, splitDotEnv, []string{"db"})
	if err != nil || len(r.Blockers) > 0 {
		t.Fatal(err, r.Blockers)
	}
	if strings.Join(r.Services, ",") != "db" {
		t.Fatalf("services %v", r.Services)
	}
	for _, bad := range []string{"name: shop", "web:", "uploads", "internal: true", "networks:"} {
		if strings.Contains(r.Compose, bad) {
			t.Errorf("target still has %q:\n%s", bad, r.Compose)
		}
	}
	if !strings.Contains(r.Compose, "pg:/var/lib/postgresql/data") {
		t.Errorf("target lost the volume:\n%s", r.Compose)
	}
	if r.Env != "DB_PASSWORD=s3cret\n" {
		t.Errorf("env %q", r.Env)
	}
	if strings.Contains(r.Source, "postgres:17") || strings.Contains(r.Source, "  pg:") || !strings.Contains(r.Source, "# the shop front") {
		t.Errorf("source:\n%s", r.Source)
	}
	if strings.Contains(r.Source, "depends_on: [db") || !strings.Contains(r.Source, "worker") {
		t.Errorf("depends_on:\n%s", r.Source)
	}
	if len(r.Hints) != 1 || r.Hints[0].Port != 5432 || r.Hints[0].From != "web" || !r.RestNeedsMoved || r.MovedNeedsRest {
		t.Errorf("hints %+v", r.Hints)
	}

	// web and worker share a volume, so they travel together
	r, err = splitStack(ctx, "shop", compose, splitDotEnv, []string{"web"})
	if err != nil || len(r.Blockers) > 0 {
		t.Fatal(err, r.Blockers)
	}
	if strings.Join(r.Services, ",") != "web,worker" || len(r.Added) != 1 || !strings.Contains(r.Added[0].Reason, "uploads") {
		t.Fatalf("coupling: %v %+v", r.Services, r.Added)
	}

	r, err = splitStack(ctx, "shop", compose, splitDotEnv, []string{"web", "db"})
	if err != nil || len(r.Blockers) != 1 || !strings.Contains(r.Blockers[0], "every service") {
		t.Fatalf("all services: %v %v", err, r.Blockers)
	}
	if _, err := splitStack(ctx, "shop", compose, "", []string{"nope"}); err == nil {
		t.Error("an unknown service was accepted")
	}
}

func TestSplitStackBlocksSharedAnchorsAndContainers(t *testing.T) {
	r, err := splitStack(context.Background(), "a", `services:
  one:
    image: busybox
    environment: &common
      TZ: UTC
  two:
    image: busybox
    environment: *common
`, "", []string{"two"})
	if err != nil || len(r.Blockers) != 1 || !strings.Contains(r.Blockers[0], "&common") {
		t.Fatalf("anchor: %v %v", err, r.Blockers)
	}
	r, err = splitStack(context.Background(), "a", `services:
  one:
    image: busybox
    network_mode: container:vpn
  two:
    image: busybox
`, "", []string{"one"})
	if err != nil || len(r.Blockers) != 1 {
		t.Fatalf("container namespace: %v %v", err, r.Blockers)
	}
}
