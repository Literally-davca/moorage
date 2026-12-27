# Návrhy 50 nových šablon pro `moorage-templates`

Vyloučeny jsou šablony, které už v `moorage` nebo `moorage-templates` existují (`actual-budget`, `adminer`, `caddy`, `gitea`, `mariadb`, `postgres`, `static-site`, `valkey`, `vaultwarden`, `whoami`), a nástroje, které Moorage sám nahrazuje nebo řeší přes add-ony (`Dockge`, `Uptime Kuma`, `Dozzle`, `Beszel`, `Trivy`, `Restic`).

U každé položky je uvedeno ID složky, náročnost na RAM / vhodnost pro RPi (`arm64`) a proměnné, které šablona v Moorage automaticky vygeneruje (`password` / `hex32`).

---

## 1. Soubory, fotky a dokumenty (1–8)

| # | ID šablony | Název | Služby / RPi (`arm64`) | Popis a generované proměnné |
|---|---|---|---|---|
| **1** | `immich` | **Immich** | Server + ML + Postgres (`pgvector`) + Valkey · RPi 5 (4–8 GB) / VPS | Plnohodnotná náhrada Google Photos s mobilní zálohou. Generuje `DB_PASSWORD`. |
| **2** | `paperless-ngx` | **Paperless-ngx** | App + Postgres + Valkey · RPi OK (~600 MB) | Archivace a OCR naskenovaných dokumentů, smluv a účtenek. Generuje `SECRET_KEY`, `DB_PASSWORD`, `ADMIN_PASSWORD`. |
| **3** | `nextcloud` | **Nextcloud** | App + Cron + MariaDB + Valkey · RPi OK (~500 MB) | Vyladěný osobní cloud (soubory, kalendář, kontakty) s Valkey cache a cronem. Generuje `DB_PASSWORD`, `MYSQL_ROOT_PASSWORD`, `ADMIN_PASSWORD`. |
| **4** | `seafile` | **Seafile** | App + MariaDB + Memcached · RPi výborné (~300 MB) | Velmi rychlá a úsporná synchronizace souborů (jádro v C). Generuje `DB_PASSWORD`, `ADMIN_PASSWORD`. |
| **5** | `syncthing` | **Syncthing** | 1 kontejner · RPi výborné (~40 MB) | Přímá P2P synchronizace složek mezi PC, telefonem a RPi bez centrálního cloudu. |
| **6** | `stirling-pdf` | **Stirling-PDF** | 1 kontejner · RPi OK (~250 MB) | Lokální webový nástroj pro úpravy PDF (spojování, komprese, podpisy, převody). |
| **7** | `pairdrop` | **PairDrop** | 1 kontejner · RPi výborné (~30 MB) | Sdílení souborů přes prohlížeč ve stylu AirDrop (funguje na LAN i přes internet). |
| **8** | `filebrowser` | **File Browser** | 1 kontejner · RPi výborné (~25 MB) | Jednoduchý webový správce souborů nad zvolenou složkou se sdílenými odkazy. |

---

## 2. Poznámky, wiki a produktivita (9–15)

| # | ID šablony | Název | Služby / RPi (`arm64`) | Popis a generované proměnné |
|---|---|---|---|---|
| **9** | `outline` | **Outline** | App + Postgres + Valkey · RPi OK (~350 MB) | Rychlá týmová i osobní wiki ve stylu Notion (napojitelná na OIDC/Authentik). Generuje `SECRET_KEY`, `UTILS_SECRET`, `DB_PASSWORD`. |
| **10** | `bookstack` | **BookStack** | App + MariaDB · RPi výborné (~200 MB) | Přehledná dokumentace členěná na poličky, knihy a kapitoly. Generuje `APP_KEY`, `DB_PASSWORD`. |
| **11** | `memos` | **Memos** | 1 kontejner (SQLite) · RPi výborné (~25 MB) | Ultralehké rychlé poznámky a deník s Markdownem a štítky (Go). |
| **12** | `affine` | **AFFiNE** | App + Postgres + Valkey · spíš VPS / RPi 8 GB | Open-source spojení Notion dokumentů a nekonečného kreslicího plátna (Miro). Generuje `DB_PASSWORD`. |
| **13** | `vikunja` | **Vikunja** | 1 kontejner (SQLite) · RPi výborné (~40 MB) | Úkolovník, seznamy a Kanban nástěnky (náhrada Todoist/Trello) s CalDAV podporou. Generuje `VIKUNJA_SERVICE_JWTSECRET`. |
| **14** | `calcom` | **Cal.com** | App + Postgres · spíš VPS (~500 MB) | Plánování schůzek a rezervační stránky (náhrada Calendly). Generuje `NEXTAUTH_SECRET`, `CALENDSO_ENCRYPTION_KEY`, `DB_PASSWORD`. |
| **15** | `excalidraw` | **Excalidraw** | 1 kontejner · RPi výborné (~20 MB) | Ručně kreslené diagramy a schémata přímo v prohlížeči. |

---

## 3. Domácnost, finance a osobní život (16–21)

| # | ID šablony | Název | Služby / RPi (`arm64`) | Popis a generované proměnné |
|---|---|---|---|---|
| **16** | `mealie` | **Mealie** | 1 kontejner (SQLite) · RPi výborné (~150 MB) | Správa receptů s jednoklikovým importem z webu, jídelníček a nákupní seznamy. |
| **17** | `homebox` | **HomeBox** | 1 kontejner (SQLite) · RPi výborné (~25 MB) | Domácí inventář věcí, umístění v krabicích, záručních listů a účtenek. |
| **18** | `wallos` | **Wallos** | 1 kontejner (SQLite) · RPi výborné (~50 MB) | Evidování měsíčních/ročních předplatných a upozornění před stržením platby. |
| **19** | `firefly-iii` | **Firefly III** | App + Cron + MariaDB · RPi OK (~250 MB) | Detailní správa osobních financí, účtů a kategorií výdajů. Generuje `APP_KEY` (`hex32`), `STATIC_CRON_TOKEN`, `DB_PASSWORD`. |
| **20** | `ghostfolio` | **Ghostfolio** | App + Postgres + Valkey · RPi OK (~300 MB) | Sledování zhodnocení investic (akcie, ETF, krypto) se soukromím na vlastním serveru. Generuje `ACCESS_TOKEN_SALT`, `JWT_SECRET_KEY`, `DB_PASSWORD`. |
| **21** | `linkwarden` | **Linkwarden** | App + Postgres · RPi OK (~350 MB) | Ukládání záložek s automatickou offline kopií stránky (článek nezmizí, když web skončí). Generuje `NEXTAUTH_SECRET`, `DB_PASSWORD`. |

---

## 4. Čtečky, média a knihovny (22–28)

| # | ID šablony | Název | Služby / RPi (`arm64`) | Popis a generované proměnné |
|---|---|---|---|---|
| **22** | `jellyfin` | **Jellyfin** | 1 kontejner · RPi OK (~300 MB) | Domácí mediální server pro filmy, seriály a hudbu s TV i mobilními klienty. |
| **23** | `navidrome` | **Navidrome** | 1 kontejner · RPi výborné (~35 MB) | Lehký hudební streamovací server (vlastní „Spotify“ kompatibilní se Subsonic appkami). |
| **24** | `audiobookshelf` | **Audiobookshelf** | 1 kontejner · RPi výborné (~120 MB) | Server na audioknihy a podcasty s pamatováním rozposlouchaného místa na mobilu. |
| **25** | `freshrss` | **FreshRSS** | 1 kontejner (SQLite) · RPi výborné (~60 MB) | Rychlá a nenáročná čtečka RSS/Atom kanálů a newsletterů. |
| **26** | `miniflux` | **Miniflux** | App + Postgres · RPi výborné (~80 MB) | Minimalistická, extrémně rychlá RSS čtečka v Go s mobilní API podporou. Generuje `ADMIN_PASSWORD`, `DB_PASSWORD`. |
| **27** | `karakeep` | **Karakeep (Hoarder)** | App + Meilisearch + Chrome · RPi 4/5 OK (~450 MB) | Ukládání odkazů, výstřižků a obrázků s bleskovým fulltextem a volitelným AI tagováním. Generuje `NEXTAUTH_SECRET`, `MEILI_MASTER_KEY`. |
| **28** | `kavita` | **Kavita** | 1 kontejner · RPi výborné (~150 MB) | Moderní čtečka e-knih (EPUB, PDF) a komiksů s vestavěnou webovou čtečkou a OPDS. |

---

## 5. Síť, DNS, proxy a notifikace (29–35)

| # | ID šablony | Název | Služby / RPi (`arm64`) | Popis a generované proměnné |
|---|---|---|---|---|
| **29** | `adguard-home` | **AdGuard Home** | 1 kontejner · RPi výborné (~50 MB) | Síťové blokování reklam a trackerů na úrovni DNS + lokální domény v domácí síti. |
| **30** | `pihole` | **Pi-hole** | 1 kontejner · RPi výborné (~60 MB) | Klasický DNS ad-blocker pro celou domácí síť nebo Tailscale. Generuje `WEBPASSWORD`. |
| **31** | `traefik` | **Traefik + Socket Proxy** | Traefik + Socket Proxy · RPi / VPS (~50 MB) | Reverzní proxy s automatickým Let's Encrypt HTTPS a odděleným read-only přístupem k Docker socketu. |
| **32** | `nginx-proxy-manager` | **Nginx Proxy Manager** | 1 kontejner (SQLite) · RPi OK (~150 MB) | Reverzní proxy a správa SSL certifikátů s jednoduchým klikacím webovým rozhraním. |
| **33** | `wg-easy` | **wg-easy (WireGuard)** | 1 kontejner (`NET_ADMIN`) · RPi / VPS (~30 MB) | WireGuard VPN server s webovým UI a generováním QR kódů pro telefony. Generuje `PASSWORD_HASH` / heslo. |
| **34** | `openspeedtest` | **OpenSpeedTest** | 1 kontejner · RPi výborné (~20 MB) | Měření reálné propustnosti Wi-Fi, LAN nebo Tailscale tunelu přímo v prohlížeči. |
| **35** | `ntfy` | **ntfy** | 1 kontejner · RPi výborné (~25 MB) | Vlastní push notifikační server pro telefon i desktop – přímo napojitelný do alertů v Moorage. |

---

## 6. Bezpečnost, identita a soukromí (36–40)

| # | ID šablony | Název | Služby / RPi (`arm64`) | Popis a generované proměnné |
|---|---|---|---|---|
| **36** | `pocket-id` | **Pocket ID** | 1 kontejner (SQLite) · RPi výborné (~35 MB) | Ultralehký OIDC provider postavený čistě na Passkeys / biometrii – ideální pro přihlašování do Moorage (M10). |
| **37** | `authentik` | **Authentik** | Server + Worker + Postgres + Valkey · spíš VPS (~800 MB) | Kompletní SSO brána (OIDC, SAML, Forward-Auth pro Traefik/Caddy). Generuje `AUTHENTIK_SECRET_KEY`, `DB_PASSWORD`. |
| **38** | `authelia` | **Authelia** | App + Valkey · RPi výborné (~50 MB) | Lehký 2FA a SSO portál v Go před interní webové služby. Generuje `JWT_SECRET`, `SESSION_SECRET`, `STORAGE_ENCRYPTION_KEY`. |
| **39** | `searxng` | **SearXNG** | App + Valkey · RPi výborné (~120 MB) | Soukromý metavyhledávač agregující výsledky Google/DuckDuckGo/Brave bez profilování. Generuje `SEARXNG_SECRET`. |
| **40** | `privatebin` | **PrivateBin** | 1 kontejner · RPi výborné (~25 MB) | Šifrovaný jednorázový pastebin (text je šifrován v prohlížeči, server ho nikdy nevidí) – skvělý pro posílání hesel. |

---

## 7. Automatizace, AI a pomůcky (41–45)

| # | ID šablony | Název | Služby / RPi (`arm64`) | Popis a generované proměnné |
|---|---|---|---|---|
| **41** | `n8n` | **n8n** | App + Postgres · RPi OK (~300 MB) | Vizuální automatizace workflow, webhooků a propojení stovek služeb. Generuje `N8N_ENCRYPTION_KEY`, `DB_PASSWORD`. |
| **42** | `changedetection` | **changedetection.io** | App (+ volitelný Playwright) · RPi OK (~120 MB) | Hlídání změn textu, dostupnosti zboží nebo cen na libovolném webu s notifikací. |
| **43** | `open-webui` | **Open WebUI** | 1 kontejner · RPi OK (~250 MB) | Vlastní chatovací rozhraní nad OpenAI / Anthropic / Gemini API nebo vzdálenou Ollamou. Generuje `WEBUI_SECRET_KEY`. |
| **44** | `cyberchef` | **CyberChef** | 1 kontejner · RPi výborné (~20 MB) | Lokální sada nástrojů pro dekódování Base64, JWT, certifikátů, regulárních výrazů a hashů (data neopouští prohlížeč). |
| **45** | `it-tools` | **IT-Tools** | 1 kontejner · RPi výborné (~20 MB) | Přehledná sbírka 80+ vývojářských a síťových kalkulaček (CIDR, cron, crontab, UUID, chmod, diff). |

---

## 8. Vývoj, analytika a úložiště (46–50)

| # | ID šablony | Název | Služby / RPi (`arm64`) | Popis a generované proměnné |
|---|---|---|---|---|
| **46** | `forgejo` | **Forgejo** | 1 kontejner (SQLite) · RPi výborné (~100 MB) | Lehký komunitní Git server s podporou Forgejo Actions. |
| **47** | `glitchtip` | **GlitchTip** | Web + Worker + Postgres + Valkey · spíš VPS (~500 MB) | Open-source sběrač chyb a pádů aplikací plně kompatibilní se Sentry SDK. Generuje `SECRET_KEY`, `DB_PASSWORD`. |
| **48** | `umami` | **Umami** | App + Postgres · RPi OK (~180 MB) | Rychlá a přehledná webová analytika bez cookies (nevyžaduje cookie lištu). Generuje `APP_SECRET`, `DB_PASSWORD`. |
| **49** | `plausible` | **Plausible CE** | App + Postgres + ClickHouse · pouze VPS (~1,2 GB) | Pokročilá webová analytika bez cookies pro větší weby. Generuje `SECRET_KEY_BASE`, `DB_PASSWORD`. |
| **50** | `garage` | **Garage S3** | 1 kontejner · RPi výborné (~40 MB) | Lehký S3-kompatibilní objektový sklad v Rustu (čistá open-source náhrada MinIO, ideální cíl pro Restic zálohy). Generuje `RPC_SECRET`, `ADMIN_TOKEN`. |
