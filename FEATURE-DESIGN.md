# Moorage – návrh nových funkcí a add-onů (2026-11-24)

Samostatný návrhový dokument vytvořený mimo `PLAN.md` a `ROADMAP.md`. Shrnuje dohodnuté rozšíření **jádra Moorage** (odznaky v navigaci, vylepšené Checks a Status Pages, Dependencies vč. auto-restartu, Compose Linter s auto-přepisem do `.env`, plná náhrada Dozzle, ruční sidecar add-ony s multi-host podporou) a **7 vybraných add-onů** (5 vestavěných vč. MCP serveru a integrace s Coolify, 2 sidecar).

---

## Přehled rozdělení

| Oblast | Položka | Kam patří |
|---|---|---|
| **Navigace, Checks & Status Pages** | Odznaky `Monitoring`/`Image updates`, HTTP status kódy, více stacků/HTTP URL v jednom checku (`Partially down`), max. 3 okna údržby na Status Pages, deduplikace proxy URL | Jádro (`Core`) |
| **Dependencies** | Správa hran v grafu, blast radius, zoom/pan, filtry a auto-restart závislých stacků | Jádro (`Core`) |
| **Compose & `.env`** | Oprava chyby `Add variable` (`=`), bezztrátový přepínač `S komentáři / Bez komentářů` vedle Save, Linter & Quick fixy, auto-přesun `environment` do `.env` a nevyužité proměnné | Jádro (`Core`) |
| **Logy (Dozzle parita)** | Globální prohlížeč logů + split-view, JSON/ANSI/úrovně, historie `--since` a export `.log` | Jádro (`Core`) |
| **Správa Add-ons** | Ruční přidání sidecaru (`+ Custom add-on`), vlastní HTTPS katalogy, přesun stacku do `add-ons` a multi-host `(id, host_id)` | Jádro (`Core`) |
| **Settings, Síť & Zálohy** | Plná šířka UI napříč celým `Settings`, vyčištění `General` + samostatné `Backups`, IP/domény hostů, živé URL, sdílené proměnné a `Connections` v UI i `MOORAGE_*` env | Jádro (`Core`) |
| **Webový terminál** | Terminál přímo do OS hosta (`MOORAGE_HOST_TERMINAL=true`) + terminál pro všechny kontejnery (vč. Coolify a standalone) | Jádro (`Core`) |
| **Rolling deploy & Externí Docker** | Zero-downtime Rolling / Safe-swap s `-prev` auto-rollbackem + správa externích stacků a kontejnerů mimo `/opt/stacks` (`MOORAGE_MANAGE_EXTERNAL`) | Jádro (`Core`) |
| **Plánovač úloh** | Cron / Scheduled Tasks pro stacky i `docker exec` (`stack-scheduler`) | Builtin add-on |
| **Bezpečnost Dockeru** | Docker Socket Proxy Guard (`socket-proxy-check`) | Builtin add-on |
| **Okamžité updaty (místo Diun)** | Registry Webhooks pro GHCR, Docker Hub a Gitea (`registry-webhooks`) | Builtin add-on |
| **AI & automatizace** | MCP Server pro vzdálené agenty se scopes, maskováním `.env` a schvalováním (`mcp-server`) | Builtin add-on |
| **Integrace s Coolify** | „Menší bratr“ Coolify: lidská jména a skupiny místo UUID, ovládání, deploy logy a `.env` přes Coolify API (`coolify-integration`) | Builtin add-on |
| **Prometheus & Dashboardy** | Rozšíření `prometheus-grafana`: generátor Grafana dashboardů (+ 1-click Push), VictoriaMetrics/Prometheus scrape & alertů a Homepage/Glance/Homarr snippetů | Builtin add-on |
| **Monitoring hosta** | Beszel Hub (`beszel-hub`) a Beszel Agent (`beszel-agent`) | Sidecar add-ons (`moorage-addons`) |

---

## Část 1 – Jádro Moorage (`Core`)

### 1.1 Navigace, Checks (HTTP status kódy, více cílů v jednom checku) & Status Pages

**Cíl:** Jedním pohledem do horní lišty (`Shell.svelte`) poznat stav systému, v Checks umožnit pohodlný výběr HTTP status kódů i sdružení více stacků nebo HTTP adres do jedné kontroly s třístavovým vyhodnocením (`Up` / `Partially down` / `Down`), a udržet veřejné Status Pages přehledné.

#### Rozhodnutí
1. **Vždy nejvýše jeden odznak na položku** *(rozhodnutí uživatele)*:
   - **`Monitoring`:**
     - Kontroly pokryté aktivním oknem údržby už v backendu dostávají `state.status === 'maintenance'` (nikoliv `'down'`), takže u nich modrá automaticky přebíjí červenou.
     - Pokud je alespoň jedna povolená kontrola **mimo údržbu** v chybovém stavu (`down` nebo `degraded` / `Partially down`), zobrazí se **červený odznak** s počtem těchto kontrol.
     - Jinak pokud právě běží alespoň jedno aktivní okno údržby (`w.state === 'active'`), zobrazí se **modrý odznak** s počtem aktivních oken údržby.
     - Jinak se nezobrazí žádný odznak (nikdy se nevykresluje `0`).
   - **`Image updates`:**
     - Pokud u některého spravovaného stacku poslední automatická aktualizace (`policy = auto`) skončila chybou, zobrazí se **červený odznak** s počtem selhání.
     - Jinak pokud existují služby s novým digestem nebo novějším tagem (u stacků s politikou `notify` nebo `auto`), zobrazí se **modrý odznak** s počtem dostupných aktualizací.
     - Stacky s politikou `off` se do odznaku nezapočítávají.
2. **Podzáložky v `MonitoringView.svelte`** *(rozhodnutí agenta – konzistence)*:
   - Podzáložka `Checks` nese červený počet chybujících kontrol (jen pokud `> 0`), podzáložka `Maintenance` nese modrý počet aktivních oken údržby (jen pokud `> 0`).
3. **Design tokeny (`.interface-design/system.md`)** *(rozhodnutí agenta)*:
   - Aby se modrý odznak nepletl s oranžovým akcentem `--buoy` ani se žlutým `--signal` (`Degraded` / `Partially down`), přidáme sémantickou dvojici pro klidný/informativní stav v obou tématech (kontrast ≥ 4,5:1):
     - Tmavý režim (`deep water`): `--info: #4DA3FF`, `--info-text: #8CC4FF`, `--info-wash: rgba(77, 163, 255, .16)`.
     - Světlý režim (`sailcloth`): `--info: #1D6FD8`, `--info-text: #1858AC`, `--info-wash: rgba(29, 111, 216, .12)`.
4. **Jeden lehký souhrnný dotaz místo 3 pollingů** *(rozhodnutí agenta – výkon)*:
   - Místo samostatného volání `/api/checks`, `/api/maintenance` a `/api/updates` každých 15 s přidáme lehký čtecí endpoint `GET /api/nav-summary` (čte čistě z paměti/SQLite, nikdy nevolá Docker registry).
5. **Výběr jednoho nebo více HTTP status kódů u HTTP kontrol (`CheckForm.svelte`)** *(rozhodnutí uživatele)*:
   - Backend (`statusOK` a `ValidStatusSpec` v `internal/monitor/probe.go`) už dnes umí vyhodnocovat čárkou oddělené jednotlivé kódy i rozsahy (např. `"200"`, `"200,204"`, `"200-299,401"`), v UI je ale zatím jen obyčejné textové políčko.
   - V `CheckForm.svelte` ho nahradíme **multi-select chip/tag výběrem** (po vzoru Uptime Kumy):
     - Rychlý výběr z běžných kódů a rozsahů (`200`, `201`, `204`, `200-299`, `301`, `302`, `300-399`, `401`, `403`, `404`),
     - Možnost vybrat **jen jediný konkrétní kód** (např. pouze `200` nebo pouze `204`) i **libovolnou kombinaci více kódů a rozsahů** (např. `200` + `401`),
     - Možnost dopsat vlastní kód (`100–599`) nebo rozsah (`200-204`) přímo z klávesnice (`Enter` / čárka vytvoří štítek, `Backspace` nebo `×` ho odebere) s okamžitou validací.
   - Do API (`form.settings.status`) se štítky serializují zpět jako `"200,204"`, takže není nutná žádná DB migrace a všechny stávající kontroly se do štítků automaticky načtou.
6. **Více stacků nebo více HTTP URL v jednom checku + stav `Partially down`** *(rozhodnutí uživatele)*:
   - **Zadání v `CheckForm.svelte` a uložení v `settings` JSONu checku:**
     - **`http` check:** místo jediné URL lze přidat 1 až 20 URL (`settings.urls: string[]`; pro 1 URL zpětně kompatibilní s `target`). Všechny URL v checku sdílejí nastavení metody, akceptovaných status kódů, keywordu, hlaviček, timeoutu a lokací sond; při kontrole se dotazují paralelně (max. 5 současně, každá URL ověřena přes `netguard`).
     - **`stack` check:** multi-select umožní vybrat **1 nebo více stacků i napříč různými hosty** (`settings.stacks: { hostId: string; stack: string }[]`).
   - **Třístavové vyhodnocení (`Up` / `Partially down` / `Down`):**
     - Cíle, které jsou právě v 3minutovém ztišení po deployi (`DeploySilence`) nebo v aktivním okně údržby (`MaintenanceWindow`), se z aktuálního průchodu dočasně vyjmou, aby běžný deploy jednoho stacku neshodil skupinový check *(rozhodnutí uživatele)*. Jsou-li v údržbě/ztišení úplně všechny cíle checku, má celý check stav `maintenance` / `silenced`.
     - Ze zbývajících aktivních cílů:
       - **Všechny běží (`ok == total`):** stav **`Up`** (`up`, zelená `--afloat`), latence = maximum ze skupiny.
       - **Něco neběží, ale ne vše (`0 < ok < total`):** nový stav **`Partially down`** (`degraded`, jantarová `--signal` z `.interface-design/system.md`), zpráva vypíše přesný seznam selhávajících cílů (např. `1/4 down: api.emptypockets.eu (HTTP 502)`).
       - **Nic neběží (`ok == 0`):** stav **`Down`** (`down`, červená `--adrift`).
   - **Dopad do alertů, grafu sond, metrik a Status Pages:**
     - Přechod do `Partially down` (po vyčerpání `retries`) otevře incident a odešle alert s výpisem spadlých cílů; zhoršení `Partially down → Down` aktualizuje incident (a pošle eskalační zprávu), návrat všech cílů do `Up` incident uzavře a pošle recovery.
     - V pásku sond (`Strip.svelte`) se tik `Partially down` vykreslí barvou `--signal` v plné výšce podle latence (na rozdíl od údržby, která má sníženou výšku 10 px).
     - V detailu checku se zobrazí rozpad stavu jednotlivých URL / stacků v posledním běhu (podobně jako u multi-location kontrol).
     - Na veřejné Status Page se položka ukáže jako **`Partially down`** (bez vyzrazení interních URL či názvů stacků!) a v `/metrics` přibude `moorage_check_state{state="degraded"}`.
7. **Status Pages – nejvýše 3 okna údržby** *(rozhodnutí uživatele)*:
   - Veřejná status stránka (`internal/status/maintenance.go`, dnes `maxPlanned = 10` + neomezené `active`) zobrazí v součtu **nejvýše 3 okna údržby** (`len(active) + len(planned) <= 3`).
   - Přednost mají právě probíhající okna (`active`, seřazená od dřívějšího začátku) a zbývající místa do 3 doplní nejbližší nadcházející okna (`planned` v horizontu 7 dní).
   - Příznak `covered` u jednotlivých služeb na status stránce se počítá před tímto oříznutím, takže i při 5 souběžných oknech mají všechny dotčené služby správný štítek `Maintenance`.

#### Hraniční stavy
- Při chybě sítě nebo odhlášení odznak tiše zůstane na poslední známé hodnotě / zmizí bez poskakování lišty.
- Při změně čísla/stavu odznaku se přepočítá `measureEl` v `Shell.svelte`, takže přetečení do menu `More` zůstane přesné a odznak se propíše i dovnitř `More` a mobilní zásuvky.
- Pokud uživatel z pole HTTP status kódů odstraní všechny štítky, zobrazí se zástupný štítek výchozího chování (`200-399 (default)`), aby bylo vždy jasné, které kódy projdou.
- U checku s jediným stackem nebo jedinou URL se stav `Partially down` nikdy neobjeví (chová se beze změny jako `Up` / `Down`).

---

### 1.2 Vylepšené `Dependencies` + automatický restart závislých stacků (`DepsView.svelte`)

**Cíl:** Proměnit statický SVG nákres závislostí v interaktivní provozní mapu se správou hran, náhledem kaskády a volitelným automatickým zotavením závislých aplikací.

#### Rozhodnutí
1. **Správa hran přímo na stránce Dependencies** *(rozhodnutí uživatele)*:
   - Tlačítko `+ Add dependency` přímo v hlavičce `DepsView.svelte` (výběr `Host / Stack` → `Depends on Host / Stack` s okamžitou validací duplicity a cyklů).
   - V seznamu hran pod grafem i v detailním popoveru po kliknutí na hranu/uzel v grafu přibudou akce:
     - `Ignore` / `Unignore` u automaticky detekovaných hran,
     - `Delete` u ručně přidaných hran,
     - přepínač politiky **Auto-restart** (viz bod 4).
   - Mutace jsou přístupné jen pro `admin` a zapisují se do R1 Audit logu.
2. **Interaktivní zvýraznění řetězce a dopadu – Blast radius** *(rozhodnutí uživatele)*:
   - **Hover** na uzel dočasně zvýrazní související podstrom; **kliknutí** na uzel ho připne (`selectedNode`) a ukáže kompaktní plovoucí kartu uzlu:
     - stav stacku, počet kontejnerů a tlačítko `Open stack →` (první tap na mobilu nezpůsobí nechtěný odchod ze stránky),
     - **Depends on (upstream):** přímé i tranzitivní závislosti (odlišené barvou hrany),
     - **Used by / Blast radius (downstream):** kolik a které stacky jsou na něm závislé (max. hloubka 3, shodně s kaskádovými alerty) – nesouvisející uzly a hrany v SVG ztmavnou (`opacity: 0.2`).
3. **Zoom, posun plátna (pan) a filtry** *(rozhodnutí uživatele)*:
   - Čisté SVG s maticovou transformací bez externích knihoven: tažení myší/prstem posouvá plátno, kolečko mění měřítko (`0.4×` až `2.0×`), v rohu grafu ovládací lišta `+`, `−`, `Fit`.
   - Přepínače filtrů nad grafem: `Only unhealthy`, `Hide external`, `Show standalone` (vykreslí i stacky bez hran) a `Hide ignored`.
4. **Automatický restart závislých stacků** *(rozhodnutí uživatele)*:
   - Na každé hraně `A depends on B` (v DB tabulce `stack_deps` sloupec `auto_restart TEXT NOT NULL DEFAULT 'off'`) lze nastavit:
     - `off` *(výchozí)* – pouze seskupování kaskádových alertů, žádný zásah do kontejnerů,
     - `on_recover` – jakmile se nadřazený stack `B` vrátí ze stavu `Down` zpět do `Up` a drží stabilně `Up` (včetně healthchecků) po dobu **20 s** *(stabilizační prodleva, aby se aplikace nerestartovala do napůl nabíhající DB)*, Moorage automaticky spustí `restart` závislého stacku `A`,
     - `on_recover_and_deploy` – kromě zotavení z výpadku restartuje `A` i po dokončeném `Deploy` nebo `Auto-update` nadřazeného stacku `B` (ideální pro sdílený VPN/Gluetun nebo reverzní proxy kontejner).
   - **Pojistky proti restartovací bouři** *(rozhodnutí agenta)*:
     - Cooldown **15 minut** na tutéž hranu (pokud DB padá dokola, nespustí nekonečnou kaskádu restartů; zapíše varování do Logbooku).
     - Dodržuje topologické pořadí po vrstvách (nejdřív přímí potomci, pak tranzitivní, max. hloubka 3; uzly v cyklu `inCycle` se vždy přeskočí).
     - Nikdy nerestartuje stack, který je úmyslně zastavený (`Stopped`), mimo `MOORAGE_STACKS_DIR`, v aktivním okně údržby nebo na `MOORAGE_READ_ONLY` agentovi.
     - Ztiší kontroly restartovaného stacku na 3 minuty a zapíše událost do **Logbooku** (`Auto-restarted after <upstream> recovered/deployed`) i **Audit logu**.

#### Hraniční stavy
- Na úzkém displeji (`< 640 px`) zůstává plně funkční kartový seznam pod grafem včetně nastavení `Auto-restart`, `Add`, `Ignore` a `Delete`.
- Pokud je u detekované hrany zapnutý `auto_restart != 'off'`, re-detekce závislostí tuto volbu zachová.

---

### 1.3 Compose Linter, Auto-extrakce `.env` & přehled nevyužitých proměnných

**Cíl:** Zabránit rozbitým deployům i úniku tajemství do `compose.yaml` a udržet pořádek mezi `compose.yaml` a `.env`.

#### Rozhodnutí
1. **Automatický přepis `environment` hodnot z `compose.yaml` do `.env`** *(rozhodnutí uživatele)*:
   - Kdykoliv uživatel v editoru `NewStack` / `StackDetail` uloží stack (nebo klikne na formátování/náhled), všechny **doslovné hodnoty** v `services.<svc>.environment` (mapový zápis `KEY: hodnota` i seznamový `- KEY=hodnota`, kde hodnota není čistá `${...}` reference) se:
     1. zapíší do `.env` souboru stacku (`KEY=hodnota` se zachováním komentářů a pořadí),
     2. v `compose.yaml` nahradí za `KEY: ${KEY}` (doslovná hodnota se z `compose.yaml` smaže).
   - **Pravidla pro kolize a hraniční případy:**
     - Dvě služby se stejným klíčem a **shodnou** hodnotou (např. `TZ: Europe/Prague`) sdílejí v `.env` jedinou proměnnou `TZ=Europe/Prague`.
     - Dvě služby se stejným klíčem a **odlišnou** hodnotou (např. `web` má `PORT=3000` a `api` má `PORT=4000`) vytvoří prefixované proměnné `WEB_PORT=3000`, `API_PORT=4000` a v compose `PORT: ${WEB_PORT}` / `PORT: ${API_PORT}`.
     - Pokud klíč v `.env` již existuje s jinou neprázdnou hodnotou, editor na rozdíl upozorní před přepsáním.
     - Escapované `$$` výrazy a passthrough položky bez hodnoty (`- FOO`) se nemění.
2. **Informace o nevyužitých proměnných v `.env`** *(rozhodnutí uživatele)*:
   - Pokud stack nenačítá celý `.env` přes `env_file: .env`, Linter i hlavička `EnvEditor.svelte` (v režimu `Variables` i `Raw`) zobrazí neblokující přehled všech klíčů definovaných v `.env`, na které se v `compose.yaml` nikde neodkazuje (*„3 unused variables in `.env`: `OLD_PORT`, `TEST_KEY`, …“*).
   - U přehledu bude tlačítko pro ruční odstranění vybrané / všech nevyužitých proměnných jedním klikem – **nikdy** se ale nemažou automaticky na pozadí při běžném uložení, aby nepřišly vniveč připravené proměnné.
3. **Rozdělení pravidel Linteru** *(rozhodnutí uživatele)*:
   - **Blokující při Save i Deploy (`error` – červené, nepustí uložení):**
     - Neplatná syntaxe YAML / Compose schématu (`compose-go`), prázdný soubor, velikost `> 512 KB`, neplatný `.env`.
     - Služba nemá ani `image`, ani `build`.
     - Duplicitní publikovaný host port na stejné IP a protokolu uvnitř téhož stacku.
     - Odkaz na nedefinovanou lokální síť, volume nebo `depends_on` službu v rámci `compose.yaml`.
     - Heslo / token / secret napsaný natvrdo mimo `environment:` (např. v `command:` nebo URL s `user:pass@host`).
   - **Blokující pouze při Deploy (`deploy_error` – uložit rozpracovaný stack lze, nasadit ne):**
     - Povinná proměnná `${PROMĚNNÁ}` v `compose.yaml` (bez výchozí hodnoty `:-` / `-`), která v `.env` chybí nebo je prázdná.
     - Kolize publikovaného host portu s jiným **právě běžícím** kontejnerem na tomtéž hostu.
   - **Neblokující varování (`warning`) a tipy (`info`) + jednoklikové Quick fixy:**
     - DB a interní porty (`5432`, `3306`, `6379`, `27017`, `9200`, `11211`) publikované bez `127.0.0.1:` (`warning`) → **Quick fix:** doplnit `127.0.0.1:`.
     - Chybějící `restart:` politika (`info`) → **Quick fix:** doplnit `restart: unless-stopped`.
     - Zastaralý top-level klíč `version:` (`info`) → **Quick fix:** smazat řádek `version:`.
     - Tajemství detekované v `command:` (`error`) → **Quick fix:** vytáhnout do `.env` jako `${SVC_SECRET}`.
     - Nevyužité proměnné v `.env` (`info`) → **Quick fix:** odstranit vybrané z `.env`.
     - Zvýšená oprávnění: `privileged: true`, `network_mode: host`, `pid: host`, přímý mount `/var/run/docker.sock` (`warning`).
     - Pohyblivý tag `:latest` / chybějící tag, chybějící `mem_limit` a chybějící `healthcheck` (`info`).
4. **Oprava tlačítka `Add variable` v `EnvEditor.svelte` / `dotenv.ts` (bugfix)** *(rozhodnutí uživatele)*:
   - **Příčina chyby:** `add('', '')` zapíše do `.env` prázdné přiřazení `=\n`, které ale `assignRe` v `parseEnv` nepozná jako proměnnou (vyžaduje aspoň 1 znak před `=`) a klasifikuje ho jako skrytý komentář (`kind: 'other'`). Vstupní pole se tak v UI vůbec nevykreslí a validátor `.env` nahlásí chybu syntaxe na řádku `=`.
   - **Oprava:** Nově přidané rozpracované řádky bez názvu klíče držet v UI stavu editoru (s automatickým fokusem do pole `NAME`) a do serializovaného `.env` textu je propisovat teprve po zadání neprázdného názvu; osamocené `=` při načtení existujícího `.env` bezpečně odfiltrovat/opravit na editovatelný řádek.
5. **Dvě zobrazení Compose editoru (`S komentáři` / `Bez komentářů`) vedle tlačítka `Save`** *(rozhodnutí uživatele)*:
   - Přímo v liště vedle tlačítka `Save` v `StackDetail.svelte` i `NewStack.svelte` přibude přepínač zobrazení **`Comments` / `Clean (no comments)`** (volba zapamatovaná v `localStorage`).
   - **Bezztrátové přepínání a ukládání:** V režimu `Clean` editor skryje celořádkové `# ...` i inline `# ...` komentáře a srazí vícenásobné prázdné řádky. Uživatel může v čistém pohledu normálně upravovat i kliknout na **`Save`** – nedotčené bloky/řádky si na pozadí zachovají své původní komentáře ze souboru (doplněné o volitelnou vedlejší akci *„Strip comments permanently“*, pokud chce komentáře opravdu trvale odstranit).

---

### 1.4 Plná náhrada Dozzle přímo v jádru Moorage (`Logs`)

**Cíl:** Pokrýt v Moorage vše, kvůli čemu by jinak vedle něj muselo běžet Dozzle – globální pohled přes celý host, čitelné strukturované logy a pohled do historie.

#### Rozhodnutí
1. **Globální stránka `Logs` + Split-view** *(rozhodnutí uživatele)*:
   - Nová položka `Logs` v horní navigaci (`Shell.svelte`) a v `Ctrl+K` Command Palette.
   - Multi-select filtr kontejnerů seskupený podle stacků (včetně externích kontejnerů na hostu); každý řádek v multi-streamu nese barevný štítek `stack/service`.
   - Tlačítko **Split view** rozdělí obrazovku na 2 nezávislé panely logů vedle sebe.
2. **Strukturované JSON logy, ANSI barvy a filtr úrovní** *(rozhodnutí uživatele)*:
   - Detekce JSON objektů (vytažení `level`/`msg` na řádek + rozklikávací tabulka všech polí s kopírováním hodnoty).
   - Bezpečný převod ANSI SGR barev na CSS třídy (žádné surové `innerHTML` kvůli XSS).
   - Rychlé filtry úrovní: `All`, `Error`, `Warn`, `Info`, `Debug` + `stderr only`.
3. **Historie podle času a stažení `.log`** *(rozhodnutí uživatele)*:
   - Rozsahy `Live (tail 300)`, `Last 15m`, `1h`, `6h`, `24h` a vlastní `From – To` (`Since`/`Until` v Docker API) + tlačítko `Load older lines` při vyscrollování nahoru.
   - Streamovaný export `GET /api/hosts/{host}/logs/download` (limit 50 MB, záznam v R1 Audit logu).

---

### 1.5 Ruční sidecar add-ony, vlastní katalogy, přesun stacku do `add-ons` & multi-host podpora

**Cíl:** Umožnit správci přidat do společného stacku `add-ons` jakýkoliv vlastní pomocný kontejner (exporter, agenta, forwarder logů, autoheal), připojit vlastní repozitáře add-onů a instalovat sidecar add-ony nezávisle na více hostů (např. RPi i VPS současně).

#### Rozhodnutí
1. **Multi-host instalace sidecar add-onů (`(id, host_id)`)** *(rozhodnutí uživatele)*:
   - Tabulka `installed_addons` přejde z primárního klíče `(id)` na **`(id, host_id)`** (doplněná o `custom INTEGER NOT NULL DEFAULT 0`, `compose_fragment TEXT` a `env_keys TEXT`).
   - Stejný katalogový i ručně přidaný sidecar (např. `beszel-agent`, `trivy-scanner` nebo vlastní `node-exporter`) lze nainstalovat, zapínat/vypínat (`scale: 0`) a odinstalovat na každém zapisovatelném hostu zvlášť (`PUT / DELETE /api/addons/{id}?host={hostId}`).
2. **Formulář `+ Custom add-on` v `Settings → Add-ons`** *(rozhodnutí uživatele)*:
   - Tlačítko **`+ Custom add-on`** otevře dialog s poli:
     - `Name` a `ID` (slug `^[a-z0-9][a-z0-9_-]{0,56}$`), `Category` (výběr existující nebo vlastní), `Description`,
     - cílový host (nebo multi-select více zapisovatelných hostů pro hromadné nasazení),
     - editor `compose.yaml` + `.env` (včetně převodu **`docker run …` → Compose**).
   - Před uložením proběhne **Compose Linter** a **automatický přesun doslovných `environment` hodnot do `.env`** stacku `add-ons` (při kolizi názvu klíče v `.env` sdíleného stacku `add-ons` se klíč automaticky prefixuje `<ADDON_ID>_`).
   - Služby se přes `mergeAddonCompose` označí labelem `moorage.addon=<id>`, sloučí do stacku `add-ons` a spustí přes `up` (při chybě startu se `add-ons` stack vrátí na předchozí stav, aby neohrozil ostatní běžící sidecary).
   - Nainstalovaný vlastní sidecar má štítek `Custom` a tlačítko **`Edit`**, které otevře pouze jeho uložený `compose_fragment` a příslušné `.env` proměnné bez nutnosti ručně upravovat celý sloučený `add-ons` stack.
3. **Vlastní HTTPS katalogy add-onů (`Addon sources`)** *(rozhodnutí uživatele)*:
   - Po vzoru `Template sources` lze v `Settings → Add-ons` přidat vlastní HTTPS URL na `index.json` (chráněno přes `netguard`, limit 1 MiB na soubor, volitelný přepínač pro interní LAN/Gitea server, lokální cache při výpadku zdroje).
4. **Přesun existujícího stacku pod Add-ons (`Move to add-ons`)** *(rozhodnutí uživatele)*:
   - U běžného spravovaného stacku (`StackDetail.svelte`, mimo self-stack `moorage` a samotný `add-ons`) přibude akce **`Move to add-ons`**:
     - Zkontroluje kolize názvů služeb se stackem `add-ons` na tomtéž hostu; pokud stack používá relativní bind-mounty (`./data`), přesune je bezpečně do podsložky `/opt/stacks/add-ons/<id>/...` a u pojmenovaných Docker volumes zachová `name: <původní_stack>_<volume>`, aby kontejner naběhl nad **existujícími daty bez kopírování**.
     - Zastaví původní stack (`down` bez `-v`), sloučí ho do `add-ons`, spustí `up` a teprve po úspěšném startu odstraní původní složku stacku (se záznamem v `history.git` i R1 Auditu a přesměrováním případných `stack` kontrol na `add-ons`).

#### Hraniční stavy
- Na hostech s `MOORAGE_READ_ONLY=true` se host v nabídce instalace / přesunu sidecaru nenabízí.
- Při odinstalaci posledního sidecaru na daném hostu se prázdný stack `add-ons` čistě odstraní (stávající chování `removeAddonFromCompose`).

---

### 1.6 Síťové adresy, sdílené proměnné a napojení služeb v `Settings` (+ `MOORAGE_*` env parita)

**Cíl:** Sjednotit všechna síťová nastavení a napojení okolních služeb na jedno místo v `Settings` s obousměrnou paritou k `MOORAGE_*` proměnným prostředí – cokoliv lze pohodlně naklikat v UI (uložené v SQLite) a cokoliv lze přebít/uzamknout přes `.env` kontejneru (`FromEnv`).

#### Rozhodnutí
1. **Jednotný model `Env > DB (FromEnv)` a živé uplatnění bez restartu** *(rozhodnutí uživatele)*:
   - Je-li nastavena `MOORAGE_*` proměnná v prostředí procesu, má vždy přednost a v UI se u pole zobrazí odznak `Set via environment` (read-only).
   - Není-li v env nastavena, admin ji upraví v UI a změna (včetně `Public URL`, `Status URL` a `OIDC`) se uplatní **okamžitě v paměti bez nutnosti restartovat kontejner Moorage**.
   - Všechna uložená tajemství (tokeny, hesla, S3 klíče, OIDC secret) jsou v API vždy write-only (`isSet: true`, v UI maskovaná `********`) a součástí šifrovaného exportu `backupcrypt`.
2. **Síťové adresy Hubu a jednotlivých Hostů** *(rozhodnutí uživatele)*:
   - **Na úrovni Hubu (`Settings → General`):**
     - `Public URL` (`MOORAGE_PUBLIC_URL`) – odkazy v alertech, RSS a OIDC callback.
     - `Status Page URL` (`MOORAGE_STATUS_PUBLIC_URL`) – veřejná adresa pro samostatný status listener.
     - `Agent Connect Address` (`MOORAGE_AGENT_PUBLIC_ADDR`, např. `100.87.100.2:5081` nebo `ep-pi.taild63e2c.ts.net:5081`) – automaticky předvyplní `MOORAGE_HUB` ve vygenerovaném `compose.yaml` při párování nového hosta (`Add a host`).
   - **Na úrovni každého Hosta (`Settings → Hosts`, lokální hub přes `MOORAGE_HOST_IP` / `MOORAGE_BASE_DOMAIN`):**
     - `Primary IP / Hostname` (např. `100.87.100.2` na RPi, `85.239.155.192` na VPS) – kontejnery publikující port bez explicitního `moorage.url` dostanou funkční klikací odkaz `http://<host-ip>:<port>` místo mrtvého `localhost`.
     - `Base Domain` (např. `pi.emptypockets.eu`, `emptypockets.eu`) – při nasazování šablony (`Templates`) na daného hosta automaticky předvyplní URL/doménu místo `localhost` / `example.com`.
3. **Sdílené globální proměnné (`Settings → Shared variables`)** *(rozhodnutí uživatele)*:
   - Výchozí proměnné (`MOORAGE_DEFAULT_TZ`, `MOORAGE_ACME_EMAIL`, `MOORAGE_PUID`, `MOORAGE_PGID`) + libovolné vlastní páry `KEY=VALUE` (s volbou globálně vs. pro vybraného hosta a volitelným příznakem `secret`).
   - Automaticky předvyplní shodně pojmenovaná pole v šablonách (`TZ`, `ACME_EMAIL`, `DOMAIN`…) a v `EnvEditoru` u stacků nabídnou vložení sdílené proměnné jedním klikem.
4. **Centrální napojení externích služeb (`Settings → Connections`) s tlačítkem `Test connection`** *(rozhodnutí uživatele)*:
   - **OIDC / SSO (`MOORAGE_OIDC_*`):** Issuer URL, Client ID, Client Secret, Scopes, Groups claim, mapování rolí (`admin` / `viewer`) a `Allow local login` přímo v UI. Tlačítko `Test OIDC discovery` ověří `.well-known/openid-configuration` před uložením, aby se admin nemohl vymknout.
   - **Coolify (`MOORAGE_COOLIFY_URL`, `MOORAGE_COOLIFY_TOKEN`):** Výchozí i per-host napojení na Coolify API `/api/v1` s testem spojení a volbou povolit privátní/Tailscale IP v `netguard`.
   - **Docker Registry přihlášení (`MOORAGE_REGISTRIES` JSON / UI seznam):** Server (`ghcr.io`, `docker.io`, vlastní Gitea/Harbor), uživatel a token. Hub je přes mTLS tunel bezpečně předá oprávněným agentům pro kontrolu image updatů i `docker compose pull` – odpadá ruční mountování `/docker-config/config.json`.
   - **Vzdálené úložiště šifrovaných záloh (`MOORAGE_BACKUP_S3_*` / `MOORAGE_BACKUP_WEBDAV_*`, `MOORAGE_BACKUP_PASSWORD`, `MOORAGE_BACKUP_SCHEDULE`):** Automatické odesílání lokálně zašifrovaných záloh hubu (`backupcrypt`) do S3 / Garage / R2 nebo WebDAV podle plánu + retence posledních N záloh a tlačítko `Backup & test now`.
   - **Sesterské panely (`MOORAGE_GRAFANA_URL`, `MOORAGE_BESZEL_URL` + vlastní odkazy):** Zobrazí přímé prokliky na kartě hosta (*Open in Beszel ↗*), v Monitoringu (*Open Grafana ↗*) a v `Ctrl+K` Command Palette.
5. **Plná UI šířka napříč celým `Settings`, oprava `General` a samostatná podzáložka `Backups`** *(rozhodnutí uživatele)*:
   - **Plná šířka všech podzáložek v `Settings`:** Odstranění nekonzistentních `max-width` omezení na obalech všech sekcí (`GeneralSettingsView` `680px`, `NotificationsView` `820px`, `HostsView` `880px`, `UsersView` / `TemplateSources` / `AddonsView` `920px`), aby každá podzáložka lícovala na **100 % šířky obsahu** stejně jako horní lišta `.subtabs` a `AuditView.svelte`.
   - Oprava chybných CSS tříd tlačítek v `GeneralSettingsView.svelte` (`btn-primary` místo neplatného `btn primary`, `btn-danger` místo `btn danger`).
   - Vyčlenění formuláře **Backup & restore** (ruční `.mbk` export/import + automatické S3/Garage/WebDAV zálohy) do vlastní podzáložky **`Settings → Backups`**, aby `General` nebyl zahlcený.
   - Odstranění duplicitní karty `Prometheus metrics` z `General` (spravuje se jednotně v `Settings → Add-ons` pod `prometheus-grafana`).
   - Tabulka **Environment locks** zobrazí bezpečnostní příznaky pro **všechny připojené hosty/agenty** (`Read-only`, `Manage external`, `Container terminal`, `Host terminal`, `Self-update`), nejen pro samotný proces Hubu.

#### Bezpečnostní výjimka (nikdy v UI, vždy jen env na daném stroji)
- Nízkoúrovňové bezpečnostní zámky hosta (`MOORAGE_READ_ONLY`, `MOORAGE_MANAGE_EXTERNAL`, `MOORAGE_EXTRA_STACKS_DIRS`, `MOORAGE_TERMINAL`, `MOORAGE_HOST_TERMINAL`, `MOORAGE_EXEC`, `MOORAGE_TRUSTED_PROXIES`, `MOORAGE_LISTEN`) zůstávají v UI pouze jako přehled stavu (`EnvLocks`), nikdy přepisovatelné z webu, aby kompromitovaný účet nemohl odemknout read-only agenta, rozšířit přístup k filesystému hostitele nebo podvrhnout forward-auth proxy.

---

### 1.7 Webový terminál hosta (`Host terminal`) i všech jednotlivých kontejnerů

**Cíl:** Zpřístupnit webový terminál (xterm.js) jak pro libovolný jednotlivý kontejner na hostu (včetně Coolify a standalone kontejnerů), tak přímo do operačního systému samotného hosta (RPi / VPS) bez nutnosti ukládat do Moorage SSH klíče.

#### Rozhodnutí *(rozhodnutí uživatele)*
1. **Terminál jednotlivých kontejnerů (`MOORAGE_TERMINAL=true`):**
   - Funguje pro **všechny běžící kontejnery** na hostu – spravované stacky, externí/Coolify stacky i samostatné kontejnery mimo Compose (dostupné z karty stacku i z globálního přehledu kontejnerů/logů).
   - Je-li na hostu `MOORAGE_TERMINAL=false`, tlačítko `Terminal` se pro `admin` už beze stopy neschová, ale zobrazí se uzamčené s jasnou nápovědou (*„Set `MOORAGE_TERMINAL=true` on this host to enable container terminal“*).
2. **Terminál přímo do OS hosta (`MOORAGE_HOST_TERMINAL=true`):**
   - Samostatný env příznak **`MOORAGE_HOST_TERMINAL=true`** na daném stroji (oddělený od `MOORAGE_TERMINAL`, nikdy nezapínatelný z UI, vždy vypnutý při `MOORAGE_READ_ONLY=true`).
   - Tlačítko **`Host terminal`** v hlavičce hosta a v `Settings → Hosts` (pouze pro `admin`) otevře interaktivní relaci přes `GET /api/hosts/{host}/ws/host-terminal`:
     - Běží-li Moorage / agent jako nativní binárka na hostu → otevře přímo lokální PTY (`bash` / `sh`).
     - Běží-li v `scratch` kontejneru → agent přes Docker API vytvoří krátkodobý pomocný kontejner (label `moorage.role=host-shell`, skrytý v `IsInternalContainer`, `AutoRemove: true`, `pid: host`) a spustí `nsenter -t 1 -m -u -i -n -- /bin/bash` (fallback `/bin/sh`) přímo v namespace hostitele – bez nutnosti konfigurovat nebo ukládat SSH klíče.
   - Stejná pravidla bezpečnosti a auditu jako u kontejnerů: max. 4 souběžné relace, 15min idle timeout, 8h limit, okamžité ukončení procesů při zavření tabu/odhlášení a zápis metadat relace do 1letého R1 Audit logu (nikdy se nezaznamenává psaný vstup ani výstup).

---

### 1.8 Rolling Deploy & Safe Fast-Swap s Auto-Rollbackem

**Cíl:** Nasazovat nové verze stacků (ručně i při automatických image updatech) bez výpadku u služeb za reverzní proxy a s automatickým návratem k předchozímu kontejneru při selhání u portově vázaných nebo databázových služeb.

#### Rozhodnutí *(rozhodnutí uživatele)*
1. **Volba na úrovni stacku + u tlačítka Deploy:**
   - U každého spravovaného stacku lze nastavit strategii `Standard recreate` vs. **`Rolling / Safe-swap`** (a u samotného tlačítka `Deploy` jednorázově zvolit z rozbalovací šipky).
   - Zvolená strategie stacku se automaticky použije i při **Image Auto-update (M8)** a po příchozím **Registry Webhooku**.
2. **Automatické dvourežimové vyhodnocení po službách:**
   - **Režim A – Zero-downtime Parallel Swap (0 ms výpadek):**
     - Použije se automaticky pro bezstavové služby za reverzní proxy (nemají pevný host `ports:`, nemají pevné `container_name` a nejde o databázový image/volume ani `moorage.stateful=true`).
     - Nejprve stáhne image (`pull`), vedle běžícího kontejneru nastartuje novou instanci na stejných sítích a s týmiž proxy labely, vyčká na stav `healthy` (nebo stabilní běh po dobu 10 s, nemá-li `healthcheck`), nechá Traefik/Caddy převzít provoz (3s drain) a teprve poté čistě ukončí (`SIGTERM`) a smaže starý kontejner.
     - Pokud nová instance spadne nebo neprojde healthcheckem v limitu (výchozí 60 s), odstraní se pouze nová instance – starý kontejner celou dobu běžel bez výpadku.
   - **Režim B – Safe Fast-Swap s `-prev` Auto-Rollbackem:**
     - Použije se pro služby s pevným host portem (např. `127.0.0.1:8080:8080`) nebo stavovou databází, kde nemohou běžet 2 instance současně.
     - Nejprve dopředu stáhne image (`pull`), pak v milisekundách zastaví a přejmenuje starý kontejner na `<name>-moorage-prev` (skrytý v UI přes `IsInternalContainer`), nastartuje nový kontejner a po dobu 30 s sleduje jeho běh / `healthcheck`.
     - Spadne-li nový kontejner nebo přejde do `unhealthy`, Moorage ho zastaví, okamžitě vrátí `<name>-moorage-prev` zpět do provozu, zapíše auto-rollback do **Logbooku**, pošle alert a u `Auto` image updatu přepne politiku na `Notify`. Po úspěšném ověření `-moorage-prev` smaže.

---

### 1.9 Správa Docker stacků a kontejnerů mimo výchozí složku (`MOORAGE_MANAGE_EXTERNAL`)

**Cíl:** Povolit správci (přes env proměnnou na daném hostu) ovládat i Docker Compose projekty mimo `MOORAGE_STACKS_DIR` (`/opt/stacks`) a samostatné `docker run` kontejnery – a tam, kde má Moorage přístup k souborům na disku, odemknout i plnou editaci `compose.yaml`.

#### Rozhodnutí *(rozhodnutí uživatele)*
1. **Env proměnné na hostu / agentovi (nikdy nezapínatelné z webu):**
   - **`MOORAGE_MANAGE_EXTERNAL=true`** *(výchozí `false`)* – odemyká správu externích Docker zdrojů na daném hostu (vždy přebito, pokud je `MOORAGE_READ_ONLY=true`).
   - **`MOORAGE_EXTRA_STACKS_DIRS=/cesta1:/cesta2`** *(volitelné)* – seznam dalších povolených složek se stacky kromě `MOORAGE_STACKS_DIR`.
2. **Dvě úrovně správy při `MOORAGE_MANAGE_EXTERNAL=true`:**
   - **Úroveň 1 – Ovládání přes Docker Engine API (i bez namountované složky):**
     - U jakéhokoliv externího Compose stacku i u **samostatných kontejnerů mimo Compose (`Standalone containers`)** zpřístupní akce `Start`, `Stop`, `Restart` (a `Pull & Recreate` kontejneru se zachováním jeho stávajících parametrů), se ztišením kontrol a zápisem do R1 Audit logu.
     - *(Výjimka: Coolify stacky při zapnutém `coolify-integration` jdou nadále primárně přes Coolify API, aby se nerozbil stav v Coolify; vlastní self-stack Moorage zůstává chráněný.)*
   - **Úroveň 2 – Plná správa `compose.yaml` a `.env` na disku:**
     - Leží-li stack v některé ze složek `MOORAGE_EXTRA_STACKS_DIRS` (nebo je jeho `com.docker.compose.project.working_dir` v kontejneru Moorage reálně dostupný a zapisovatelný na disku a nejde o dočasný `/artifacts/...` či vygenerovaný `/data/coolify/...` adresář), Moorage ho povýší na plně spravovaný: funguje editace `compose.yaml` + `.env`, Linter, `Deploy / Rolling deploy`, `Pull`, `Down` i historie verzí v `history.git` (s kontrolou proti path-traversalu).

---

## Část 2 – Vybrané Add-ons

### 2.1 Builtin add-on: `stack-scheduler` (Cron / Scheduled Tasks)

- **Kde se zapíná:** `Settings → Add-ons` (`kind: builtin`, kategorie `Automation`).
- **Co umí** *(rozhodnutí uživatele)*:
  1. **Akce nad stackem:** `restart`, `start`, `stop`, `pull + up` podle 5polového cronu.
  2. **Příkaz v kontejneru (`exec`):** spuštění příkazu ve vybrané službě stacku (např. `pg_dump`, `php occ cron:run`).
- **Bezpečnost a provoz:** Pouze `admin`; na `MOORAGE_READ_ONLY=true` odmítnuto agentem; `exec` vyžaduje na hostu `MOORAGE_EXEC=true` nebo `MOORAGE_TERMINAL=true`; max. 1 souběžný běh téže úlohy, timeout 15 min, ztišení kontrol při `restart`/`stop`, zápis do Logbooku + Audit logu a alert při nenulovém exit kódu.

---

### 2.2 Builtin add-on: `socket-proxy-check` (Docker Socket Proxy Guard)

- **Kde se zapíná:** `Settings → Add-ons` (`kind: builtin`, kategorie `Security`).
- **Co umí:** Detekuje kontejnery a stacky s přímým `/var/run/docker.sock` (`rw` = kritické, `:ro` = varování kvůli čtení cizích env proměnných) nebo nešifrovaným TCP `:2375` a nabízí průvodce pro vložení `tecnativa/docker-socket-proxy` na interní síti s minimálními oprávněními.

---

### 2.3 Builtin add-on: `registry-webhooks` (Okamžité zjištění image místo Diun)

- **Kde se zapíná:** `Settings → Add-ons` (`kind: builtin`, kategorie `Automation`).
- **Co umí** *(rozhodnutí uživatele)*: Generuje pojmenované webhook endpointy `POST /api/webhooks/registry/{token}` pro **GHCR**, **Docker Hub** a **Gitea / Harbor** (rate-limit, konstantní porovnání tokenu, volitelný `X-Hub-Signature-256`). Po pushi okamžitě spustí kontrolu M8 pro dotčené stacky (s 15s debounce oknem a volbou aplikovat `Auto` stacky ihned mimo časové okno).

---

### 2.4 Builtin add-on: `mcp-server` (MCP pro vzdálené AI agenty)

**Cíl:** Umožnit vzdálenému AI agentovi (Antigravity, Claude Code, Cursor, automatizace) bezpečně diagnostikovat výpadky, spravovat provoz a připravovat nebo nasazovat stacky přes protokol MCP – bez přístupu k SSH a bez možnosti přečíst tajemství nebo smazat data.

#### Architektura a autentizace
- **Kde se zapíná:** `Settings → Add-ons` (`kind: builtin`, kategorie `Integrations`). Dokud je add-on vypnutý (nebo neexistuje žádný aktivní token), endpoint `POST /mcp` vrací `404` (nikdy není vystavený na `MOORAGE_STATUS_LISTEN` ani na veřejných status doménách).
- **Protokol:** Streamable HTTP MCP (`POST /mcp`, JSON-RPC 2.0, bez nutnosti lokálního binárního wrapperu).
- **Správa tokenů (`Settings → MCP tokens`, pouze `admin`):**
  - Token má název (např. `antigravity-pc`), volitelnou expiraci, v DB se ukládá pouze **SHA-256 hash** (hodnota se ukáže jen jednou při vytvoření spolu s hotovým JSON snippetem pro klienta), rate-limit na token i IP.
  - Každá akce provedená přes MCP nese v `history.git` i v **R1 Audit logu** autora `mcp:<název-tokenu>` a název zavolaného MCP nástroje.

#### Oprávnění a bezpečnostní pojistky *(rozhodnutí uživatele)*
1. **Tři úrovně oprávnění (Scopes) – žádné mazání (`delete` neexistuje):**
   - `read` *(Diagnostika)*:
     - `list_hosts`, `list_stacks`, `get_stack` (stav kontejnerů, CPU/RAM, porty, `compose.yaml`, **seznam klíčů** v `.env` bez hodnot),
     - `query_logs` (posledních N řádků / `--since` / regex / filtr `ERROR|WARN`, max. 500 řádků na volání),
     - `list_checks`, `get_incidents`, `get_stack_logbook` (včetně *„co se změnilo 2 h před incidentem“*), `get_dependencies`, `list_image_updates`, `list_templates`.
   - `operate` *(Provoz – zahrnuje `read`)*:
     - `restart_stack`, `start_stack`, `stop_stack`, `pull_stack`, `apply_image_update`,
     - `rollback_stack` (vrátí stack na zadaný git commit z `history.git` a volitelně nasadí),
     - `run_check_now`, `create_maintenance_window`.
   - `deploy` *(Tvorba a úpravy – zahrnuje `operate`)*:
     - `validate_compose` (vrací strukturovaný výstup nového Compose Linteru),
     - `save_stack` / `create_stack_from_template` (vyžaduje stručnou poznámku verze pro `history.git`; automaticky aplikuje extrakci literálů do `.env`),
     - `set_env_vars` (write-only zápis proměnných nebo server-side generování náhodných hesel),
     - `deploy_stack`.
2. **Přísná izolace tajemství v `.env` (Write-only)** *(rozhodnutí uživatele)*:
   - MCP **nikdy** nevrací hodnoty z `.env` do kontextu modelu – u všech proměnných vrací pouze metadata: `{ key: "POSTGRES_PASSWORD", isSet: true, usedBy: ["db"], value: "********" }`.
   - Při zakládání nebo úpravě stacku může agent buď zapsat novou hodnotu (`set_env_vars`), nebo požádat Moorage o vygenerování tajemství přímo na serveru (`generate: "password" | "hex32" | "uuid"`), takže vygenerované heslo nikdy neprojde přes LLM.
3. **Omezení na vybrané hosty a stacky (Granulární ACL)** *(rozhodnutí uživatele)*:
   - U každého tokenu lze nastavit matici oprávnění po hostech (případně globetr/whitelist stacků) – např. na `ep-pi` povolit `deploy`, zatímco na produkčním `vps` povolit jen `read` (nebo vybraný stack).
4. **Tvrdá ochrana vlastního běhu Moorage** *(rozhodnutí uživatele)*:
   - Stack samotného Moorage (self-stack detekovaný přes `engine/self.go`) i sdílený stack `add-ons` jsou pro MCP pro zápis i provozní akce (`operate`/`deploy`) **vždy zamčené** (číst jejich stav v `read` lze, měnit či zastavit nikdy).
5. **Volitelný režim „Draft / Ke schválení člověkem“** *(rozhodnutí uživatele)*:
   - U tokenu se scope `deploy` lze zapnout přepínač **`Require human approval before deploy`**.
   - V tomto režimu volání `save_stack` / `create_stack_from_template` / `deploy_stack` nezasáhne běžící kontejnery ani produkční `compose.yaml` na disku, ale uloží **návrh změny (Draft)** do SQLite (včetně diffu `compose.yaml` a seznamu dotčených/generovaných `.env` klíčů).
   - Správci se v Moorage UI ukáže odznak čekajícího návrhu (a volitelně odejde notifikace) s přehledným diffem a tlačítky **Approve & Deploy** / **Reject**.

---

### 2.5 Builtin add-on: `coolify-integration` („Menší bratr“ pro Coolify)

**Cíl:** Na hostu s běžícím Coolify proměnit nečitelný seznam UUID stacků (`1razowewtdbdivcpk0139rg0`, `cnd1hizv2khoabgi1cogyxtr`…) v přehledný, plně ovladatelný panel, kde Moorage slouží jako rychlý lehký sourozenec Coolify – pro živé logy, monitoring, závislosti, rychlý restart/redeploy i úpravu proměnných prostředí, aniž by obcházel nebo rozbíjel stav v Coolify.

#### Jak Coolify stacky na hostu fungují (zjištěno z produkčního VPS)
- Coolify vkládá do `com.docker.compose.project` neměnné **UUID** a u Git aplikací skládá compose při buildu v dočasném `/artifacts/<build-id>/` s časovým razítkem v názvu kontejneru (`...-20261107T213931`).
- Přímo na kontejnery zapisuje Docker labely: `coolify.managed=true`, `coolify.resourceName`, `coolify.projectName`, `coolify.environmentName`, `coolify.type` (`application` | `service` | `database`), `coolify.pullRequestId` a příslušné `*Uuid`.
- **Problém přejmenování a zastavených služeb:** Přejmenuje-li uživatel službu v Coolify, v Coolify DB/API se název změní ihned, ale Docker label `coolify.resourceName` na běžícím kontejneru zůstane starý až do dalšího redeploye. Zastavená služba navíc v Dockeru nemá žádný kontejner.

#### Rozhodnutí
1. **Dvouvrstvý zdroj metadat: Docker labely + Coolify REST API** *(rozhodnutí uživatele)*:
   - **Vrstva 1 (Zero-config z Docker labelů na agentovi):** Jakmile je add-on `coolify-integration` zapnutý, agent čte `coolify.*` labely z kontejnerů. I bez API tokenu (nebo když se samotné Coolify zrovna restartuje a jeho API neodpovídá) tak běžící stacky okamžitě nesou čitelné `displayName`, projekt, prostředí a typ.
   - **Vrstva 2 (Coolify API `/api/v1` na úrovni hosta):** V nastavení hosta (`Settings → Hosts` / `Add-ons`) admin zadá Coolify URL (např. `https://coolify.emptypockets.eu` nebo interní Tailscale `http://100.87.100.1:8000` – volitelný opt-in v `netguard` pro privátní/Tailscale adresu dané integrace) a Coolify Bearer API token (uložený v SQLite hubu pouze pro zápis, v UI vždy maskovaný).
     - Hub si každých 60 s (a on-demand při otevření stacku) synchronizuje `/api/v1/applications`, `/api/v1/services` a `/api/v1/databases`.
     - Jména z Coolify API mají přednost před Docker labely → **přejmenování v Coolify se v Moorage projeví okamžitě bez redeploye** a v seznamu jsou vidět i **zastavené / dosud nenasazené** Coolify zdroje.
2. **Stabilní identita přes UUID, lidské `displayName` v UI** *(rozhodnutí agenta + uživatele)*:
   - Interním identifikátorem stacku (`stack.name` v URL `#/h/<host>/stacks/<uuid>`, v tabulce `checks`, `stack_deps` i v kaskádových alertech) zůstává **neměnné Coolify UUID**.
   - Všude v UI (boční panel, nadpisy, karty Services, graf Dependencies, notifikace, Logbook) se primárně vykresluje **`displayName`** (s jemným zobrazením UUID v detailu/tooltipu, štítkem `Application` / `Service` / `Database` / `PR #N` a tlačítkem **`Open in Coolify ↗`** vedoucím přímo na kartu daného zdroje v Coolify).
   - Přejmenování služby v Coolify tak **nikdy nerozbije** existující Uptime Checks, Log Alerty ani Dependencies v Moorage.
3. **Sbalitelné skupiny v levém panelu + vyhledávání** *(rozhodnutí uživatele)*:
   - Na hostu s Coolify se postranní panel rozdělí do sbalitelných sekcí (stav uložení v `localStorage`):
     - `Managed (/opt/stacks)` – nativní Moorage stacky na daném hostu (pokud existují),
     - `Coolify · <projectName>` (případně podrozlišení prostředí `production` / `staging`), seřazené abecedně podle `displayName`,
     - `Other` – případné ostatní externí compose projekty mimo Coolify (např. `coolify-proxy` samotné Coolify infrastruktury v sekci `Coolify system`).
   - Vyhledávací pole `Search stacks` i `Ctrl+K` Command Palette prohledávají současně `displayName`, název projektu, detekované domény i surové UUID.
4. **Ovládání běhu přes Coolify API** *(rozhodnutí uživatele)*:
   - U Coolify stacků (pokud není agent v `MOORAGE_READ_ONLY=true` a uživatel má oprávnění editace) Moorage zpřístupní akce **`Restart`**, **`Start`**, **`Stop`** a **`Redeploy`** (vč. volby *Force rebuild without cache* u aplikací).
   - Tyto akce **nikdy nespouští surový `docker compose up` nad `/artifacts/...`**, ale volají odpovídající endpointy Coolify `/api/v1/.../{start,stop,restart}` a `/api/v1/deploy?uuid={uuid}`.
   - Při spuštění `Restart` / `Redeploy` z Moorage (i při detekci běžícího deploye z Coolify) Moorage automaticky **ztiší kontroly stacku na 3 minuty**, přesune se na stream deploy logu a zapíše akci do **Logbooku** i **R1 Audit logu**.
5. **Coolify build & deployment logy v Logbooku** *(rozhodnutí uživatele)*:
   - Záložka **History (Logbook)** i detail operace u Coolify aplikací načítá historii deploymentů z Coolify API (`/api/v1/applications/{uuid}/deployments`) včetně stavu (`finished`, `failed`, `in_progress`), commitu a plného výpisu build logu.
   - Funkce *„Show what changed before“* u incidentu v Moorage tak automaticky ukáže i GitHub webhook deploy, který proběhl přímo v Coolify bez kliknutí v Moorage.
   - Běžné runtime logy kontejnerů, CPU/RAM stats a webový terminál čte Moorage dál napřímo a v reálném čase přes svého `moorage-agent` na VPS.
6. **Správa Environment Variables přes Coolify API** *(rozhodnutí uživatele)*:
   - Záložka **Variables (`.env`)** u Coolify aplikací a služeb načítá a ukládá proměnné přes Coolify API (`/api/v1/{applications,services}/{uuid}/envs`) ve stejném `EnvEditor` rozhraní s maskováním tajemství a volbou **`Save & Redeploy`**.
   - Samotný Coolify `docker-compose.yaml` je v Moorage zobrazen v **read-only** náhledu s odkazem `Edit Compose in Coolify ↗`, aby nedošlo k přepsání souboru, který Coolify při příštím buildu přegeneruje.
7. **Oprava duplicitních URL v `proxy-labels` (ze screenshotu)** *(rozhodnutí agenta – bugfix v jádru)*:
   - Coolify pro každou doménu generuje v Traefik labelech zvlášť `http` router a `https` router se stejným `Host(...)`, kvůli čemuž dnes karta Services ukazuje každou doménu dvakrát (`grafana.emptypockets.eu` `grafana.emptypockets.eu`). V `extractContainerURLs` / `collectStackURLs` sjednotíme a deduplikujeme adresy podle host+path s preferencí `https://`.
8. **Detekce pomocných služeb Coolify při aktualizaci (`coolify-helper`, `coolify-sentinel` a rolling swap)** *(rozhodnutí uživatele + agenta)*:
   - Coolify během každého buildu/deploye i při vlastní aktualizaci spouští dočasný kontejner **`coolify-helper`** (`ghcr.io/coollabsio/coolify-helper`, s pracovním adresářem `/artifacts/<deployment-uuid>`) a při bezvýpadkovém rolling deployi na chvíli běží starý `<uuid>-<oldTimestamp>` i nový `<uuid>-<newTimestamp>` kontejner současně (stejný princip bezpečného updatu, jaký má Moorage ve svém `container_helper.go`).
   - Moorage v `coolify-integration`:
     - skryje jednorázové `coolify-helper` / `/artifacts/...` build kontejnery ze seznamu stacků, aby po dokončení buildu nezůstávaly viset jako falešné zastavené stacky,
     - jakmile detekuje běžící `coolify-helper` pro dané `<uuid>` nebo souběh starého a nového timestampového kontejneru (případně self-upgrade samotného Coolify), přepne zobrazený stav na **`Deploying (Coolify)…`** a automaticky **ztiší kontroly stacku**, takže odstavení starého kontejneru nikdy nevyvolá falešný `Down` alert.

---

### 2.6 Rozšíření builtin add-onu `prometheus-grafana` (Generátor dashboardů, scrape konfigurací a nástěnek)

**Cíl:** Nahradit statický odkaz na `deploy/grafana/moorage-dashboard.json` interaktivním generátorem přímo v Moorage UI, který ze živého seznamu hostů, stacků, kontrol a adres z `Settings` vyrobí hotové dashboardy, scrape pravidla i konfigurace pro homelab nástěnky.

#### Rozhodnutí *(rozhodnutí uživatele)*
1. **Generátor Grafana dashboardů na míru (JSON ke stažení / zkopírování):**
   - Šablona dashboardu je vložená přímo v binárce a dynamicky se přizpůsobí vybranému rozsahu:
     - *All hosts (Overview)* – souhrnný přehled všech připojených hostů, kontrol a stacků,
     - *Single host* (např. jen `ep-pi` nebo jen `ep-vps`),
     - *Selected stacks / checks* – cílený aplikační dashboard pro vybrané služby.
   - Volitelné předvyplnění `datasource UID`, zahrnutí nového stavu `degraded` (`Partially down`) a automatické vygenerování zpětných `Data links` z panelů v Grafaně přímo do detailu stacku/checku v Moorage (podle `Public URL` z `Settings`).
2. **Jednoklikový „Push to Grafana“ přes API:**
   - Je-li v `Settings → Connections` vyplněné `Grafana URL` a `Grafana API / Service Account Token` (`MOORAGE_GRAFANA_URL`, `MOORAGE_GRAFANA_TOKEN`, volitelně `folderUid`), tlačítko **`Push / Update in Grafana`** nahraje nebo zaktualizuje dashboard přes `POST /api/dashboards/db` (pod `netguard` s volbou povolit interní/Tailscale IP) a vrátí přímý proklik na hotový dashboard.
3. **Generátor Scrape & Alert konfigurací (VictoriaMetrics + Prometheus):**
   - **VictoriaMetrics + `vmalert`:** vygeneruje přesný `scrape_configs` blok s adresou hubu z `Settings`, bezpečným zápisem `bearer_token: "%{MOORAGE_METRICS_TOKEN}"` a hotový soubor pravidel pro `vmalert` (`moorage_host_up == 0`, `moorage_check_state{state="down"} == 1`, `moorage_check_state{state="degraded"} == 1`, selhání auto-updatu).
   - **Prometheus + Alertmanager:** vygeneruje standardní `scrape_configs` s `credentials_file` a `PrometheusRule` YAML.
   - Samotná hodnota `MOORAGE_METRICS_TOKEN` se do generovaného YAMLu nikdy nevkládá v otevřeném textu (výchozí je proměnná prostředí / soubor).
4. **Generátor snippetů pro homelab nástěnky (`Homepage`, `Glance`, `Homarr`):**
   - Ze živých stacků, jejich detekovaných adres (`moorage.url`, `proxy-labels`, případně `IP hosta + port` ze `Settings`) a stavu v Moorage vygeneruje hotovou konfiguraci ke zkopírování:
     - **Homepage (`gethomepage`):** `services.yaml` seskupené podle hostů / Coolify projektů s předvyplněnými URL a `siteMonitor` kontrolou,
     - **Glance:** `monitor` / `custom-api` blok do `glance.yml` napojený na Moorage,
     - **Homarr:** export služeb a jejich odkazů pro rychlé naplnění nástěnky.

---

### 2.7 Sidecar add-ons v katalogu `moorage-addons`: `beszel-hub` a `beszel-agent`

Obě položky přibudou do repozitáře `moorage-addons` (`index.json`) a instalují se do společného stacku `add-ons`:

1. **`beszel-hub`** (`kind: sidecar`, kategorie `Monitoring`, ~25 MB RAM): `henrygd/beszel:latest`, publikovaný na `127.0.0.1:${BESZEL_PORT:-8090}:8090`, volume `beszel-data:/beszel_data`, `moorage.url` label.
2. **`beszel-agent`** (`kind: sidecar`, kategorie `Monitoring`, ~15 MB RAM): `henrygd/beszel-agent:latest` pro libovolného hosta (RPi i VPS), `BESZEL_KEY` a `BESZEL_LISTEN` v `.env` stacku `add-ons`, podpora napojení přes `docker-socket-proxy`.

---

## Doporučené pořadí implementace

1. **Krok 1 (Navigace, Checks, Status Pages & URL fix):** `GET /api/nav-summary` + odznaky `Monitoring` a `Image updates` + `--info` tokeny + multi-select HTTP status kódů + multi-target `http`/`stack` checks (`Partially down`) + limit max. 3 oken údržby na Status Pages + deduplikace duplicitních HTTP/HTTPS odkazů v `proxy-labels`.
2. **Krok 2 (Compose, `.env`, Rolling deploy & Externí Docker):** Oprava chyby `Add variable` (`=`), bezztrátový přepínač zobrazení `Comments / Clean` vedle `Save`, auto-extrakce `environment` do `.env`, nevyužité `.env` proměnné, rozšířený `ValidateCompose` linter + Quick fixy, **Rolling / Safe-swap deploy s `-prev` auto-rollbackem** a podpora **`MOORAGE_MANAGE_EXTERNAL` / `MOORAGE_EXTRA_STACKS_DIRS`**.
3. **Krok 3 (Dependencies):** Správa hran přímo v `DepsView.svelte`, blast radius zvýraznění, zoom/pan, filtry + migrace `auto_restart` a automatický restart závislých stacků.
4. **Krok 4 (Settings plná šířka, Síť, Zálohy & Napojení služeb):** Plná UI šířka všech podzáložek v `Settings`, vyčištění `General` + samostatné `Backups`, živé `Public URL`, IP/domény hostů, `Shared variables` a `Settings → Connections` (OIDC, Coolify, Docker registry, S3/WebDAV zálohy, Grafanu/Beszel) v UI i `MOORAGE_*` env.
5. **Krok 5 (Dozzle parita & Webový terminál):** Globální stránka `Logs` + split-view + JSON/ANSI/úrovně + `--since` historie + `.log` download, terminál všech kontejnerů (vč. Coolify a standalone) a host terminál (`MOORAGE_HOST_TERMINAL=true`).
6. **Krok 6 (Správa Add-ons & nové Add-ons):** Migrace `installed_addons (id, host_id)` + `+ Custom add-on` + `Addon sources` + `Move to add-ons` → rozšíření `prometheus-grafana` o generátory → builtin `coolify-integration` (vč. detekce `coolify-helper` a rolling deployů) → `registry-webhooks` → `socket-proxy-check` → `stack-scheduler` → `mcp-server` (vč. Draft schvalování), a sidecar položky `beszel-hub` + `beszel-agent` do `moorage-addons`.

## Mimo rozsah (Out of scope)

- Přímé přepisování vygenerovaných `/data/coolify/.../docker-compose.yaml` souborů na disku mimo Coolify API (hrozilo by rozbití Coolify proxy a přepsání při příštím buildu).
- Automatické mazání nevyužitých proměnných z `.env` bez kliknutí uživatele (zobrazí se info a ruční jednoklikové vyčištění).
- Trvalé mazání stacků (`delete` / `down -v`), interaktivní terminál (`exec`), čtení hodnot z `.env` a správa uživatelů/OIDC přes MCP server.
- Plnohodnotný externí databázový sklad logů (Loki / VictoriaLogs) uvnitř binárky Moorage – náhrada Dozzle čte logy přímo z Docker engine API hostů.
