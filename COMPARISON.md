# Moorage vs. Coolify, Dokploy, CapRover, Komodo, Easypanel a Portainer BE

> Stav k 2026-11-28. Moorage podle `README.md`, `PLAN.md` (M1–M20), `ROADMAP.md`, `docs/` a kódu v `internal/`. Konkurence podle oficiálních webů a dokumentace (zdroje dole, všechny čteny 2026-11-28). Kde web něco neuvádí, je to označené „?“ nebo „(z paměti, neověřeno)“.

## Krátce

Moorage a „velcí“ řeší jiný problém:

- **Coolify, Dokploy, CapRover, Easypanel** jsou **PaaS**: z kódu v Gitu udělají běžící aplikaci (build, reverzní proxy, TLS, domény, spravované databáze). Monitoring a zálohy jsou kolem toho.
- **Komodo** a **Portainer BE** jsou **správci infrastruktury**: stacky, buildy, servery, GitOps, oprávnění.
- **Moorage** je **provozní konzole pro compose stacky**: verze, nasazení, živé logy, zdraví zvenku, alerty s kontextem, status stránky, aktualizace image s rollbackem, diagnóza problémů.

Proti Dockge a Portaineru CE je Moorage funkčně jasně dál. Proti velkým **vede v provozu a spolehlivosti** (monitoring, alerty, status stránky, aktualizace image, verze a rollback, audit, bezpečnost, RAM) a **zaostává ve všem, co dělá PaaS**: build z Gitu, push-to-deploy, preview prostředí, reverzní proxy s automatickým TLS a doménami, spravované databáze s plánovanými dumpy, Swarm a jemná oprávnění.

## Legenda stavu Moorage

| Značka | Význam |
|---|---|
| ✅ | hotovo a ověřeno (živě nebo testem proti skutečnému Dockeru/Podmanu, podle PLAN.md) |
| 🟡 | hotovo, ale neověřeno nebo ověřeno jen částečně (viz poznámka) |
| 🔧 | hotovo s odchylkou od návrhu nebo se známou mezerou |
| 💡 | jen nápad v ROADMAP.md |
| ❌ | není a ani v plánu |

U konkurence: ✓ = umí, ~ = částečně / jen v placené verzi, – = neumí, ? = oficiální web neuvádí.

## Srovnávací tabulka

### Nasazování

| Funkce | Moorage | Coolify | Dokploy | CapRover | Komodo | Easypanel | Portainer BE |
|---|---|---|---|---|---|---|---|
| Docker Compose stack | ✅ Compose v5 Go SDK, editor s validací a linterem, `.env` editor | ✓ | ✓ | ~ (import, „experimental subset“) | ✓ (UI, host, Git) | ✓ | ✓ |
| Dockerfile build | 🟡 `build:` v compose prochází Compose SDK, ale image je `FROM scratch` bez buildx; nikde neověřeno, PLAN M1 dává buildy „mimo MVP“ | ✓ | ✓ | ✓ | ✓ (i na EC2 spot) | ✓ | ✓ |
| Buildpacky (Nixpacks, Railpack, Paketo) | ❌ | ✓ Nixpacks, Railpack | ✓ Nixpacks, Railpack, Heroku, Paketo | – (captain-definition) | – | ✓ (Heroku buildpacks, z paměti) | – |
| Git push-to-deploy | 💡 GitOps sync | ✓ GitHub, GitLab, Bitbucket, Gitea + webhooky | ✓ (GitHub a další) | ✓ webhooky, `caprover deploy` | ✓ auto-deploy po push | ✓ auto-deploy, webhooky | ✓ webhook, polling, change windows |
| Nasazení po push image do registru | ✅ add-on `registry-webhooks` (GHCR, Docker Hub, Gitea, Harbor) spustí kontrolu nebo aplikaci update | ✓ (webhook z CI) | ✓ | ✓ | ✓ | ✓ | ✓ (webhook) |
| Preview prostředí pro PR | ❌ | ✓ | ✓ (GitHub PR) | – | – | ? | – |
| Verze stacku a rollback | ✅ `history.git`, diff, rollback jedním klikem, i změny mimo Moorage | ~ (rollback na předchozí build) | ✓ rollback na release | ~ | ~ (Git) | ? | ~ (Git) |
| Rolling update | 🟡 akce `rolling` v enginu (`ops.go`), v dokumentaci nepopsaná | ✓ (z paměti) | ✓ (Swarm) | ✓ (Swarm) | ✓ (Swarm) | ? | ✓ (Swarm/K8s) |
| Převod `docker run` → compose | ✅ | – | – | – | – | – | – |
| Hromadné akce nad stacky | 🟡 M19M, bez živého ověření v PLAN | ? | ? | – | ✓ (procedury) | ? | ~ |

### Reverzní proxy, TLS a domény

| Funkce | Moorage | Coolify | Dokploy | CapRover | Komodo | Easypanel | Portainer BE |
|---|---|---|---|---|---|---|---|
| Vestavěná reverzní proxy | ❌ (záměr, PLAN M1 „to je PaaS“); šablony Traefik, Caddy, NPM | ✓ Traefik nebo Caddy (i vlastní NGINX) | ✓ Traefik | ✓ NGINX s vlastními šablonami | – | ✓ Traefik | – |
| Automatické Let's Encrypt TLS | ❌ | ✓ | ✓ | ✓ | – | ✓ | – |
| Domény k aplikacím | ~ jen odkazy: detekce z labelů Traefik/Caddy/Homepage (`proxy-labels`), `moorage.url`, QR kód | ✓ | ✓ | ✓ | – | ✓ | – |
| Vlastní doména status stránky | ✅ | – | – | – | – | – | – |
| Tailscale Serve (HTTPS v tailnetu) | 🔧 M19J; ruční `tailscale serve` se u služeb jako odkaz neukáže | – | – | – | – | – | – |
| Přepnutí portu jen na VPN adresu | ✅ M19F (Fix) | – | – | – | – | – | – |

### Databáze a jejich zálohy

| Funkce | Moorage | Coolify | Dokploy | CapRover | Komodo | Easypanel | Portainer BE |
|---|---|---|---|---|---|---|---|
| Spravované databáze jedním klikem | ~ šablony PostgreSQL, MariaDB, Valkey; recepty pro linter (Postgres, MariaDB/MySQL, Mongo, MinIO) | ✓ PostgreSQL, MySQL, MariaDB, MongoDB, Redis, KeyDB, Dragonfly, ClickHouse | ✓ MySQL, PostgreSQL, MongoDB, MariaDB, Redis, libSQL | ~ one-click apps | – | ✓ Postgres, MySQL, MongoDB, Redis | – |
| Plánované dumpy DB do S3 | 💡 „databázově vědomé snapshoty“ (`pg_dump` hooky); dnes jen cron `exec` přes add-on Stack Scheduler, ručně | ✓ | ✓ | – | ~ (procedury) | ✓ (placené) | – |

### Zálohy aplikace a obnova

| Funkce | Moorage | Coolify | Dokploy | CapRover | Komodo | Easypanel | Portainer BE |
|---|---|---|---|---|---|---|---|
| Záloha konfigurace nástroje | ✅ šifrovaná `.mbk`, plánovaně na S3/WebDAV s retencí | ✓ (instance backup) | ✓ | ~ | ~ | ✓ | ✓ |
| Obnova na čistém stroji | 🟡 M20K `MOORAGE_RESTORE_FILE` (testy, bez živého ověření; jen z lokálního souboru, z S3/WebDAV 💡) | ✓ | ✓ | ? | ? | ✓ | ✓ |
| Snapshot volumes + konfigurace stacku | 🟡 M18F tar+zstd, pauza/stop/live, obnova s pre-restore snapshotem, retence; živé ověření v PLAN nezapsané | – | ✓ volume backups (neomezeně jen placené Cloud) | – | – | ✓ volume backups | – |
| Šifrované deduplikované zálohy volumes mimo server | ✅ sidecar `restic-backup` | ~ (S3 pro DB) | ✓ S3 | – | – | ✓ S3, Google Drive, Dropbox | – |
| Snapshot před aktualizací image | 🟡 per stack, výchozí vypnuto | – | – | – | – | – | – |

### Více serverů a agenti

| Funkce | Moorage | Coolify | Dokploy | CapRover | Komodo | Easypanel | Portainer BE |
|---|---|---|---|---|---|---|---|
| Více serverů | ✅ hub + agenti přes mTLS, agent volá ven → funguje za NAT | ✓ přes SSH z hubu | ✓ vzdálené servery | ✓ jen Swarm workery | ✓ agent Periphery, bez limitu serverů | ~ (cluster „alpha“, jen Business) | ✓ agent / Edge agent |
| Read-only host | ✅ vynuceno agentem | – | – | – | ~ (oprávnění) | – | ~ (RBAC) |
| Hlídání samotného hubu | ✅ watchdog s kvorem agentů (M6) | – | – | – | – | – | – |
| Swarm / Kubernetes | ❌ (záměr) | ~ Swarm (experimentální, z paměti) | ✓ Swarm | ✓ Swarm | ✓ Swarm | ~ | ✓ Swarm, K8s |
| Podman | ✅ 5.4.2 rootful i rootless (WSL, 2026-11-27) | ? | ? | – | ✓ (z paměti) | ? | ✓ |
| Instalace agenta jedním příkazem | ✅ | ✓ (SSH klíč) | ✓ | ✓ | ✓ | ? | ✓ |

### Monitoring a alerty

| Funkce | Moorage | Coolify | Dokploy | CapRover | Komodo | Easypanel | Portainer BE |
|---|---|---|---|---|---|---|---|
| CPU/RAM kontejnerů živě | ✅ | ✓ (Sentinel) | ✓ | ✓ (NetData) | ✓ | ✓ | ✓ |
| Historické metriky hosta | ~ Prometheus `/metrics` + Grafana dashboard; disk/RAM hosta jako kontrola (M19M 🟡) | ✓ grafy CPU, RAM, disk, síť | ✓ | ✓ | ✓ | ✓ (placené „advanced“) | ~ |
| Uptime sondy HTTP/TCP/ping/DNS | ✅ keyword, JSON, limit latence | – (jen health check kontejneru) | – | – | – | – | – |
| Sondy z více míst s hlasováním | ✅ (R6) | – | – | – | – | – | – |
| Alerty z logů (regex, okno) | ✅ filtrováno přímo na agentovi | ~ log drains ven (Axiom, New Relic…) | ~ odesílání logů ven (Loki, Datadog…) | – | – | – | – |
| Alert s kontextem (exit code, logy, „co se změnilo“) | ✅ + seskupení kaskády podle grafu závislostí (R5) | – | – | – | – | – | – |
| Ztišení při deployi, okna údržby | ✅ | – | – | – | ? | – | ~ (change windows pro GitOps) |
| Diagnóza „proč kontejner nejede“ s opravou | ✅ karta Problems (13 pravidel, testy na fixturách) | – | – | – | – | – | – |
| Kanály | ntfy, Telegram, Discord, Slack, Gotify, Pushover, Matrix, e-mail, webhook, Web Push | Discord, Telegram, e-mail, Slack, Pushover, webhook (část z paměti) | Slack, Discord, Telegram, e-mail a další | e-mail (?) | alertery: Slack, Discord, ntfy, webhook (z paměti) | ✓ (placené) | ~ |
| Skenování CVE v image | ✅ sidecar `trivy-scanner` | ✓ Image Scanning (blokuje rizikové deploye) | – | – | – | – | – |
| Analytika provozu proxy | ❌ | ✓ (Sentinel, nově) | – | – | – | – | – |

### Status stránky

| Funkce | Moorage | Coolify | Dokploy | CapRover | Komodo | Easypanel | Portainer BE |
|---|---|---|---|---|---|---|---|
| Veřejná status stránka | ✅ vlastní doména, RSS, oddělený port, údržba, incidenty, bez úniku interních dat | – | – | – | – | – | – |
| Statická kopie mimo server | ✅ add-on `status-snapshot` (S3, WebDAV, GitHub Pages) | – | – | – | – | – | – |

### Uživatelé, role, SSO a 2FA

| Funkce | Moorage | Coolify | Dokploy | CapRover | Komodo | Easypanel | Portainer BE |
|---|---|---|---|---|---|---|---|
| Více uživatelů | ✅ pozvánky jednorázovým odkazem | ✓ týmy | ✓ (neomezeně jen placené Cloud) | – (jedno heslo, z paměti) | ✓ | ~ (od Growth) | ✓ týmy |
| Role | ~ jen `admin` / `viewer`, bez oprávnění na stack nebo host | ✓ role per člen | ✓ Owner/Admin/Member; vlastní role jen Enterprise | – | ✓ granulární per resource | ✓ (placené) | ✓ 7 rolí per prostředí |
| 2FA | ✅ TOTP povinné pro všechny lokální, passkeys | ✓ | ? | ? | ? | ✓ | ? |
| SSO | 🟡 OIDC a forward-auth; ověřeno jen proti Dexu, skutečný Authentik/Keycloak neověřen (M10) | ✓ GitHub, GitLab, Google, Azure, Authentik… | ~ OIDC/SAML jen Enterprise | – | ✓ GitHub, Google, OIDC | ? | ✓ OIDC, LDAP, AD |
| Audit log | ✅ všechny změny, přihlášení, terminál, 1 rok | ? | ~ jen Enterprise | – | ✓ | ? | ✓ |

### API, CLI, MCP, AI

| Funkce | Moorage | Coolify | Dokploy | CapRover | Komodo | Easypanel | Portainer BE |
|---|---|---|---|---|---|---|---|
| REST API s tokeny | ✅ scoped API tokeny (stejné API jako UI) | ✓ | ✓ | ~ | ✓ REST + WebSocket | ✓ | ✓ |
| CLI | ✅ `moorage` CLI + TUI, i headless přes Unix socket | ✓ (samostatný coolify-cli, z paměti) | ✓ | ✓ | ✓ + Rust crate, NPM | ✓ | – |
| MCP server | ✅ add-on, ACL na host/stack, drafty ke schválení | ✓ | ✓ | – | – | ✓ | – |
| Vestavěný AI asistent | 🟡 M18G–M20: Anthropic, OpenAI, Gemini, Ollama, compatible; úrovně Off/Advise/Propose/Auto; RAM prohlížeče změřena jen s falešným providerem, Gemini záloha bez skutečného klíče | – | ~ „AI-assisted deployments“ | – | – | – | ~ (portainer.ai, samostatně) |

### Aktualizace image

| Funkce | Moorage | Coolify | Dokploy | CapRover | Komodo | Easypanel | Portainer BE |
|---|---|---|---|---|---|---|---|
| Kontrola nového digestu i nového tagu | ✅ | – | – | – | ~ (poll for updates, z paměti) | – | ✓ indikátor nové image |
| Auto-update v časovém okně | ✅ | – | – | – | ✓ (auto update, z paměti) | – | ~ (GitOps polling) |
| Rollback updatu jedním klikem | ✅ podle uloženého digestu | – | – | – | – | – | – |
| Aktualizace samotného nástroje | ✅ podepsané releasy (Ed25519), hub i agenti, auto-rollback; arm buildy neověřeny (M12) | ✓ automaticky | ✓ | ✓ | ✓ | ✓ | ✓ (automatické patche) |

### Bezpečnost

| Funkce | Moorage | Coolify | Dokploy | CapRover | Komodo | Easypanel | Portainer BE |
|---|---|---|---|---|---|---|---|
| Agent bez vystaveného Docker API | ✅ allowlist operací | – (root SSH na server) | – (SSH) | – | ✓ Periphery API | ? | ✓ agent |
| Webový terminál | ✅ vypnutý, zapíná jen env agenta, tikety, audit bez obsahu | ✓ | ✓ | – | ✓ | ✓ | ✓ |
| Podepsané releasy, SBOM, cosign, threat model | ✅ | ? | ? | ? | ? | ? | ? |
| Ochrana proti SSRF na metadata | ✅ `netguard` | ? | ? | ? | ? | ? | ? |
| Bezpečnostní průchod celé aplikace | 🔧 M13 bod 6 odložen uživatelem; dílčí review (M12: 17 nálezů, M20L) hotové | – | – | – | – | – | – |

### Šablony a katalog

| Funkce | Moorage | Coolify | Dokploy | CapRover | Komodo | Easypanel | Portainer BE |
|---|---|---|---|---|---|---|---|
| Počet šablon | 7 vestavěných + 44 v `moorage-templates` | 360+ | 600+ | 300+ | – | 750+ | ✓ (app templates) |
| Vlastní katalogy | ✅ HTTPS indexy, lokální složka | ~ | ~ | ✓ vlastní repo | – | ? | ✓ |
| Nový stack z názvu image | ✅ šablona / compose z repozitáře / vygenerovaný | – | – | – | – | – | – |
| Generované hodnoty | ✅ `@generate(...)` a Coolify `SERVICE_*` | ✓ `SERVICE_*` | ✓ | ✓ | – | ✓ | – |

### Nároky, licence a cena

| | Moorage | Coolify | Dokploy | CapRover | Komodo | Easypanel | Portainer BE |
|---|---|---|---|---|---|---|---|
| RAM | ✅ 39–45 MiB PSS all-in-one (změřeno 2026-11-20), limit 100 MB hlídaný v CI | min. 2 GB RAM, 2 CPU, 10 GB disk | min. 2 GB RAM, 30 GB disk | min. 1 GiB RAM, 5 GiB disk | Core + MongoDB/FerretDB (RAM web neuvádí) | ? | ? |
| Potřebné služby | jedna binárka, SQLite | Postgres, Redis, Sentinel, proxy | Postgres, Redis, Traefik (z paměti) | Swarm, NGINX | MongoDB nebo FerretDB | ? | žádné (BoltDB, z paměti) |
| Architektury | amd64, arm64, arm/v7 (arm neověřeno) | amd64, arm64 | ? | ? | ? | ? | amd64, arm64, … |
| Licence | MIT | open source (Apache-2.0, z paměti) | open source jádro + placené Enterprise funkce | Apache-2.0 | GPL-3.0 | proprietární | BE proprietární, CE zlib (z paměti) |
| Cena | zdarma | self-hosted zdarma se vším; Cloud $5/měs (2 servery) + $3/server | self-hosted zdarma; Cloud $4.50/server/měs, Startup od $15/měs; SSO, audit, vlastní role jen Enterprise | zdarma | zdarma, bez limitů | Free 3 projekty; $10.9–29.9/server/měs | zdarma do 3 uzlů; Starter $1 045/rok (5 uzlů) |

## Kde Moorage vede

1. **Zdraví zvenku jako součást stacku**: uptime sondy, sondy z více míst s hlasováním, alerty z logů, alert s kontextem a příčinou, seskupení kaskád, ztišení při deployi a okna údržby. Žádný z velkých tohle nemá; Coolify a Dokploy hlídají jen stav kontejneru a metriky.
2. **Veřejné status stránky** včetně statické kopie mimo server. Nemá je nikdo z porovnávaných.
3. **Aktualizace image s rollbackem**: digest i nové tagy, auto-update v okně, rollback podle digestu, snapshot před updatem. Blíží se jen Portainer BE (indikátor) a Komodo.
4. **Verze každé změny v Gitu** (i změn mimo Moorage), diff a rollback, časová osa stacku, incident s „co se změnilo předtím“, Rollback & Verify.
5. **Diagnóza Problems** s opravou jako diffem compose.
6. **Hub watchdog** a agent, který volá ven přes mTLS (funguje za NAT, nepotřebuje root SSH jako Coolify).
7. **Nároky**: ~40 MiB RAM proti 1–2 GB u PaaS. Na Raspberry Pi je to rozdíl, který rozhoduje.
8. **Bezpečnostní hygiena**: povinné 2FA pro všechny, passkeys, audit, podepsané releasy, SBOM, cosign, threat model, terminál vypnutý ve výchozím stavu. A **MIT bez placené vrstvy** (Dokploy a Portainer mají SSO, audit a role za paywallem).
9. **CLI + TUI + MCP + vestavěný AI asistent** s úrovněmi oprávnění. MCP mají i Coolify, Dokploy a Easypanel, vestavěného asistenta nikdo.
10. **Migrace**: import z Portaineru, Dockge, Uptime Kumy a Gatusu; čtení Coolify stacků (labely i API).

## Kde Moorage zaostává za velkými

1. **Build a deploy z Gitu** (Dockerfile, buildpacky, push-to-deploy, preview prostředí). Hlavní důvod, proč lidé volí Coolify a Dokploy.
2. **Reverzní proxy, automatické TLS a domény.** U velkých je doména a certifikát jedno pole; v Moorage musí uživatel nasadit a nastavit Traefik/Caddy sám.
3. **Spravované databáze s plánovanými dumpy do S3.** Snapshoty volumes a Restic to částečně kryjí, ale bez `pg_dump` není záruka konzistentní obnovy živé DB.
4. **Oprávnění**: jen admin/viewer. Chybí role per stack/host a týmy (Komodo, Portainer BE, Coolify).
5. **Katalog šablon**: 51 proti 300–750.
6. **Historické grafy hosta** v UI (CPU, RAM, disk, síť v čase); Moorage je deleguje na Prometheus/Grafanu.
7. **Swarm/Kubernetes**: záměrně mimo rozsah, pro homelab to nevadí.
8. **Zralost a ověření**: řada funkcí je hotová jen s testy, bez živého ověření (viz dál). Velcí mají tisíce uživatelů, kteří je denně prověřují.

## Nefunkční, neověřené a rozpracované věci v Moorage (poctivě)

Z `PLAN.md` k 2026-11-28:

- **Build z `build:` v compose**: nikde neověřen; image Moorage je `FROM scratch` bez buildx, takže build v kontejneru pravděpodobně neprojde. Ověřit, nebo v dokumentaci napsat, že se nepodporuje.
- **OIDC** ověřeno jen proti Dexu; skutečný Authentik/Keycloak, IdP na jiné doméně a RP-initiated logout neověřeny (M10).
- **Release pipeline**: arm buildy, hub pod systemd s padající binárkou a overlay v prohlížeči neověřeny (M12). Tagy `v0.1.4`–`v0.1.6` existují, takže workflow na GitHubu běží.
- **Bezpečnostní průchod celé aplikace** (M13 bod 6) odložen uživatelem.
- **M13**: horní lišta jen přes rozměry v prohlížeči; Apply & restart na agentovi ověřen jen v all-in-one.
- **R2**: prodloužení pauzy watchdogu na agentech během okna údržby nemá test a nebylo ověřeno živě.
- **M18A**: záznamník událostí kontejnerů polluje každých 30 s místo streamu Docker events (OOM se pozná jen jako exit 137); automatické Rollback & Verify jako politika stacku chybí; ruční ověření v prohlížeči zbývá.
- **M19**: společný registr nástrojů pro MCP a asistenta nevznikl (definice ve dvou souborech, asistent nemá `check_images`, `list_checks`, `list_deps`, `lint_compose`); předvolby Add host defaults se neukládají; varování o disku v Diagnostics chybí; u rootless/Docker Desktop může Apply & restart hlásit „OK“, i když Moorage z hosta není dostupný (z kódu, neověřeno).
- **M20E**: úspora paměti prohlížeče u chatu nebyla změřena na skutečném providerovi; `$state.raw` neudělán; `splitStable` bez testu (web nemá testovací framework). Hlavní příčina žraní RAM (nekonečný `$effect`) opravena a ověřena lokálně.
- **M20I**: záloha Gemini přes `/v1beta/models` otestovaná jen proti testovacímu serveru, ne se skutečným klíčem.
- **M20K**: obnova při prvním startu jen z lokálního souboru; z S3/WebDAV je v ROADMAP.
- **Nesoulad v ROADMAP.md**: „Privátní registry přihlášení“ a „Sdílené proměnné mezi stacky“ jsou vedené jako nápad, ale v kódu už jsou (`MOORAGE_REGISTRIES`, `internal/store/sharedvars.go`). `log-shipper` a `node-exporter` jsou zároveň „nápad“ v sekci Sidecar a „implementováno“ ve Schválených. Stálo by za to ROADMAP srovnat.

## Co by stálo za doplnění

Seřazeno podle přínosu pro homelab a malý tým. Jen návrhy, do `ROADMAP.md` nic nezapsáno.

1. **Reverzní proxy add-on s doménou a TLS jedním polem.** Moorage by spravoval jeden Caddy nebo Traefik a ke službě stacku přidal labely (`domain: app.example.com` → certifikát). Největší rozdíl proti PaaS z pohledu běžného uživatele, a detekci labelů už má.
2. **Plánované dumpy databází** (`pg_dump`, `mysqldump`, `mongodump`) jako hook snapshotu a úloha scheduleru, s uploadem na stejné S3/WebDAV jako `.mbk`. Už je v ROADMAP jako nápad; recepty z M18E poznají DB podle image.
3. **GitOps sync stacku** z Git repozitáře (pull compose + webhook/polling, verze do `history.git`). V ROADMAP jako nápad; s `registry-webhooks` by pokryl i CI → image → deploy.
4. **Katalog šablon**: import Coolify service templates (Moorage už rozumí `SERVICE_*` proměnným) by přidal stovky aplikací bez ruční práce. Ověřit licenci jejich katalogu.
5. **Role per host/stack** (např. operator: deploy a restart, bez terminálu a nastavení) pro malý tým.
6. **Historické grafy hosta a kontejnerů v UI** z dat, která agent už sbírá (hodinové agregace z M19M), bez nutnosti Grafany.
7. **Ověřit a dořešit build z `build:`** (buildx v helper kontejneru, jako u snapshotů), nebo podporu jasně vypnout.
8. **Obnova z S3/WebDAV při prvním startu** (už v ROADMAP) a **přesun stacku na jiný host snapshotem** (už v ROADMAP).
9. **Tunnel connector** (`cloudflared` / Pangolin) jako sidecar (už v ROADMAP): vystavení služby ven bez otevírání portů, pro homelab častý požadavek.
10. **Preview prostředí** až po GitOps; pro homelab nízký přínos.

## Zdroje (všechny čteny 2026-11-28)

- Coolify: https://coolify.io/ · https://coolify.io/docs/core/what-is-coolify · https://coolify.io/docs/start-with-self-hosted · https://coolify.io/pricing · https://coolify.io/docs/core/observability/monitoring/overview · https://coolify.io/docs/core/infrastructure/scaling/multi-server-deployments · https://coolify.io/docs/core/notifications/events · https://coolify.io/changelog
- Dokploy: https://dokploy.com/ · https://dokploy.com/pricing · https://docs.dokploy.com/docs/core · https://docs.dokploy.com/docs/core/installation · https://github.com/Dokploy/dokploy (v0.31.4, 2026-11-17)
- CapRover: https://caprover.com/
- Komodo: https://komo.do/docs/intro · https://komo.do/docs/setup · https://github.com/moghtech/komodo (v2.3.4, 2026-10-22)
- Easypanel: https://easypanel.io/ · https://easypanel.io/pricing
- Portainer: https://www.portainer.io/pricing · https://www.portainer.io/features · https://www.portainer.io/blog/portainer-community-edition-ce-vs-portainer-business-edition-be-which-should-you-install · https://docs.portainer.io/portainer-documentation/2.39-lts/release-notes
- Moorage: `README.md`, `PLAN.md`, `ROADMAP.md`, `docs/*.md`, `internal/engine/ops.go`, `internal/auth/users.go`, `internal/store/sharedvars.go`, `../moorage-templates`, `../moorage-addons`

Údaje označené „z paměti“ oficiální stránky v tento den neuváděly; před použitím navenek je ověřit.
