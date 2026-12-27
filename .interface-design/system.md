# Moorage – interface design system

> Patch 7 (2026-12-27): směr Open Workspace. Světlý režim je výchozí.

## Směr a pocit

- **Kdo:** správce vlastního homelabu/VPS. Otevírá Moorage, když chce něco nasadit, nebo když mu přišel alert a chce rychle zjistit proč.
- **Úkol (focal):** *Je můj stack v pořádku, a pokud ne, co se změnilo?*
- **Pocit:** klidný jako Open Workspace / Google Workspace: bledě modrošedé plátno, jeden bílý zaoblený panel, úzký ikonový rail, hledání v pilulce nahoře, jedna primární akce na pohled. Oranžová bóje zůstává jen na logu a akci New stack.
- **Inspirace, ne kopie:** z OW bereme shell (rail 64 px, pill hledání Ctrl+K, host pill, avatar), bílý panel radius 24, sekce a řádky bez karet uvnitř, pastelové pilulky a modré podtržení záložek. Vlastní zůstává: kotva/bóje, Logbook, pásek sond, námořní názvy tokenů.

## Slovník

- Námořní metafora žije **jen v tokenech a podpisu**. UI mluví srozumitelně anglicky (sentence case): *Stack, Container, Check, Alert, Deploy, Roll back, Maintenance*.
- Jediná výjimka: **Logbook** – sjednocená časová osa stacku.

## Tokeny

### Světlý režim (výchozí)

| Token | Hodnota | Použití |
|---|---|---|
| `--deep-water` | `#e9eef6` | plátno aplikace |
| `--card` (= `--pier` alias) | `#ffffff` | jeden bílý panel stránky (radius 24) |
| `--panel` / `--well` | `#f0f4f9` | zapuštěné povrchy: inputy, code, log viewer, hover řádků |
| `--pier-raised` | `#ffffff` + stín | menu, dialogy, paleta, asistent |
| `--foam` / `--mist` / `--haze` / `--murk` | `#1f1f1f` / `#444746` / `#5f6368` / `#80868b` | text: primární / sekundární / metadata / časové značky |
| `--primary` | `#0b57d0` | primární akce, odkazy, fokus, aktivní záložka, vybraný rail |
| `--primary-wash` / `--rail-cur-bg` | `#d3e3fd` / `#c2e7ff` (text `#001d35`) | pastelové zvýraznění, vybraná položka railu |
| `--buoy` / `--buoy-ink` | `#ff7a45` / `#2a1206` | **jen logo a New stack** |
| `--afloat-wash` / text | `#c4eed0` / `#0d652d` | Up pilulka |
| `--adrift-wash` / text | `#f9dedc` / `#8c1d18` | Down pilulka |
| `--signal-wash` / text | `#feefc3` / `#7a5c00` | Degraded / Maintenance pilulka |
| `--info-wash` / text | `#d3e3fd` / `#0b57d0` | informativní pilulka (updaty, host) |
| `--becalmed-wash` | `#e1e3e1` | Paused / Unknown / Stopped pilulka |

### Tmavý režim

Stejné poměry (rail, jeden panel, modrá primární): plátno `#13171f`, panel `#1b2029`, zapuštěné `#232a35`, text `#e3e3e3` / `#c4c7c5` / `#9aa0a6`, primární `#a8c7fa` (text na ní `#062e6f`), wash `#004a77`, pastelové stavy jako alfa odstíny. Volba tématu se ukládá per prohlížeč; bez uložené volby platí světlý.

Pravidla: barva = význam (stav nebo akce), nikdy dekorace. Uvnitř panelu žádné karty — sekce a řádky oddělené hairline (`--rope`) a mezerami. Hranice jsou alfa odstíny textové barvy.

## Typografie

- **Roboto** (400/500/700) – UI, self-hosted přes `@fontsource/roboto` (latin + latin-ext) v binárce, žádný CDN. **JetBrains Mono** – logy, čísla, hashe, časy.
- Nadpis stránky/stacku 21/500, tracking −0,01em. Sekce 13/500 `--mist`. Řádek seznamu 13,5–14/400, vybraný 500. Metadata 12–12,5 `--haze`. Souhrn stavu na Home: číslo 21/500 + popisek 12 `--haze` pod ním.
- Všechna dynamická čísla `font-variant-numeric: tabular-nums`; v kódu `slashed-zero`.
- `text-wrap: balance` nadpisy, `pretty` texty, `-webkit-font-smoothing: antialiased`.

## Prostor, tvar, hloubka

- **Shell:** rail **64 px** (logo, Home/Logs/Checks/Updates/Assistant/Settings, dole Help), nahoře pill hledání (Ctrl+K, max 520 px) + host pill + avatar, pod ním jeden bílý panel radius **24**, padding 20×22. Na detailu stacku je nad panelem kompaktní řada pilulek stacků (host souhrn + stacky + engine/složka).
- **Rádiusy:** 8 malé prvky · 12 inputy/řádky · 16 alert boxy/menu · 24 panel/dialog · 999 tlačítka, pilulky, badge, hledání.
- **Hloubka:** panel má jemný stín `0 1px 2px rgb(60 64 67/.15)`; menu/dialogy `--lift-raised`. Uvnitř panelu ploché sekce, žádný stín.
- Pod 768 px rail 56 px, panel radius 20, hledání bez kbd nápovědy.

## Podpis: pásek sond (Soundings strip)

- Každá kontrola = svislý tik **5 px široký, mezera 3 px, rádius 3 px**, výška 14–22 px podle latence, barva podle stavu.
- **Deploy kotva:** tik 3 px, plná výška 26 px, `--primary`; hover ukáže commit, autora, čas.
- Údržba: tiky `--signal` se sníženou výškou (10 px). Pod páskem legenda (up / down / deploy).

## Komponenty

| Komponenta | Míry a pravidla |
|---|---|
| **Rail item** | 56 px široká, ikona 19 px v pilulce 44×30, popisek 10/500 pod ní. Aktivní: pilulka `--rail-cur-bg`. Badge počtu vpravo nahoře (červená = selhání, modrá = informace, `0` se nevykresluje). |
| **Status badge** | pastelová pilulka 999, min. výška 21, 12/500, padding 1×10. Vždy text, stav nikdy jen barvou. |
| **Button primary** | `--primary` / `--primary-ink`, pill, výška 34 (`.btn-sm` 29). **Max. jeden na pohled** a jen kontextový (viz níže). |
| **Button New stack** | `--buoy` / `--buoy-ink` (`.btn-buoy`) – jediná oranžová akce, jen na Home. |
| **Button secondary** | průhledné, ring `--rope-stronger`, text `--primary-text`, hover `--primary-wash`. |
| **Button ghost** | bez ringu, text `--mist`, hover `--rope`. Nebezpečné akce (Down, Delete) secondary/ghost s textem `--adrift-text` a vždy s potvrzením. |
| **Input / search** | `--well`, rádius 12, výška 38; hledání nahoře je bílá pilulka výšky 46 se stínem. Fokus ring 2 px `--primary` + 5 px `--primary-wash`. |
| **Tabs** | jeden řádek (scroll-x), záložka 38 px, aktivní `--primary-text` + modré podtržení 3 px. Customize Overview zůstává vpravo v řádku záložek. |
| **Home** | souhrn stavu nahoře (up/degraded/down/stopped/image updates velkými čísly), Needs attention s důvodem a akcí (Logs/Restart, Check), stacky jako řádky/dlaždice bez karet, zdroje a vedlejší akce v tiché patičce, jediná primární akce New stack. Select mode (hromadné akce) je u seznamu stacků. |
| **Stack header** | název 21/500, pod ním pastelová badge + `running/total` + odkaz jen tady (ne v Services). Akce tiše vpravo; **kontextová primární**: Down → Restart, Degraded → Logs, Deploy jen při změnách (neuložený draft, `selfPending`, čekající image update, stack neběží), jinak žádná + text „no pending changes“. |
| **Overview** | problém první jako pastelový alert box s příčinou (detail + evidence) a akcemi; služby jako husté řádky; opakovaná aktivita sloučená („3× terminal session“); meta (host, porty, závislosti, setup) v pravém sloupci. Customize Overview zachováno. |
| **Settings** | sekce jako pill řádky vlevo v panelu, obsah ploché sekce/řádky; hosté kompaktní řádky; release notes markdown přímo v panelu bez vnořeného boxu. |
| **Log viewer** | `--well`, mono 12/1,7; zvýraznění shody `--primary-wash`. Terminál zůstává tmavý (konvence), kurzor modrý. |
| **Host switcher** | host pill nahoře vpravo; menu hostů + Manage hosts. Offline = šedá tečka + „last seen“. |

## Stavy (vždy navržené)

- **Prázdno:** pozvánka, ne omluva („Add your first stack“ + akce).
- **Načítání:** skeleton ve tvaru obsahu, žádné spinnery přes celou stránku.
- **Chyba:** co se stalo + co dělat; žádné surové výjimky.
- **Read-only stack:** zámek + vysvětlení, akce skryté, ne disabled.
- Interaktivní prvky: default, hover, active (`scale(.97)`), focus-visible, disabled jen výjimečně (s důvodem).

## Pohyb

- Mini animace: 120–200 ms, `cubic-bezier(0.23, 1, 0.32, 1)`; jen `transform` a `opacity`.
- Bez animace: přepínání stacků, příkazová paleta, proud logů.
- Popovery z místa spouštěče od `scale(.95)`; modály střed. `prefers-reduced-motion` respektováno.

## Ikony

Tabler Icons (outline, MIT) jako SVG v binárce, 15 px v tlačítkách, 19 px v railu. Logo: kotva na `--buoy` čtverci 36 px (rádius 11).

## Mimo systém (záměrně)

- Žádné grafy CPU/RAM s výplní a gradienty – sparkline 1,5 px čára.
- Žádné karty metrik v mřížce „ikona-číslo-popisek“; přehled hostu = souhrn + seznam stacků se stavem.

## Texty a i18n

- UI texty shellu, navigace a sdílených komponent jdou přes i18n vrstvu (`web/src/lib/i18n/`): katalog `en.ts` je zdroj pravdy pro klíče, `t('nav.home')` překládá s fallbackem na angličtinu, plurály přes `Intl.PluralRules`. Angličtina je zatím jediný jazyk. Nové texty přidávat přes `t()`, data ze serveru se nepřekládají.
