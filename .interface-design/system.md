# Moorage – interface design system

> Schváleno 2026-11-20 · směr „klidný přístav“

## Směr a pocit

- **Kdo:** správce vlastního homelabu/VPS. Otevírá Moorage, když chce něco nasadit, nebo když mu přišel alert a chce rychle zjistit proč.
- **Úkol (focal):** *Je můj stack v pořádku, a pokud ne, co se změnilo?*
- **Pocit:** přívětivý a klidný jako Dockge/Uptime Kuma (zaoblené karty, vzduch, čitelné písmo), ale s vlastní identitou: tmavá hladina, **oranžová bóje** jako jediný akcent, deník jako paměť stacku.
- **Inspirace, ne kopie:** z Dockge/Kumy bereme rozložení seznam + detail, zaoblení a jasný puls. Liší se: akcent (bóje místo mátové zelené), písmo (Onest), podpis (pásek sond s kotvami deployů), Logbook.

## Slovník

- Námořní metafora žije **jen v tokenech a podpisu**. UI mluví srozumitelně anglicky (sentence case): *Stack, Container, Check, Alert, Deploy, Roll back, Maintenance*.
- Jediná výjimka: **Logbook** – sjednocená časová osa stacku (deploy, commit, restart, alert, shoda v logu, audit log).

## Tokeny

### Tmavý režim (výchozí) – „deep water“ (patch 6: OW směr, neutrální, vrstvené)

| Token | Hodnota | Použití |
|---|---|---|
| `--deep-water` | `oklch(0.155 0.006 220)` | plátno aplikace (výrazně tmavší a méně saturované než obsah) |
| `--panel` | `oklch(0.198 0.007 220)` | navigační povrchy: sidebar, horní lišta, menu nastavení |
| `--card` (= `--pier` alias) | `oklch(0.238 0.008 220)` | karty obsahu (znatelně světlejší než pozadí i panel) |
| `--pier-raised` | `oklch(0.29 0.009 220)` | popover, menu, dropdown (o úroveň nad kartou) |
| `--well` | `oklch(0.172 0.006 220)` | inputy, log viewer, hledání (zapuštěné do karty) |
| `--foam` | `oklch(0.972 0.004 220)` | primární text |
| `--mist` | `oklch(0.802 0.008 220)` | sekundární text, neaktivní položky seznamu |
| `--haze` | `oklch(0.585 0.01 220)` | metadata, popisky, jednotky |
| `--murk` | `oklch(0.455 0.01 220)` | časové značky, disabled |
| `--rope` | `oklch(0.972 0.004 220 / .09)` | ring karet, jemné oddělení |
| `--rope-strong` | `oklch(0.972 0.004 220 / .15)` | oddělovače řádků |
| `--rope-stronger` | `oklch(0.972 0.004 220 / .23)` | ring sekundárních tlačítek, hover |
| `--buoy` | `oklch(0.727 0.176 41)` | **jediný akcent**: primární akce, fokus, výběr, kotvy deployů |
| `--buoy-ink` | `oklch(0.215 0.045 47)` | text na `--buoy` (kontrast ~7:1) |
| `--buoy-wash` | `oklch(0.727 0.176 41 / .15)` | vybraná položka seznamu |
| `--buoy-text` | `oklch(0.8 0.13 44)` | akcent jako text (deploy v Logbooku) |
| `--afloat` | `oklch(0.76 0.136 159)` | Up |
| `--adrift` | `oklch(0.685 0.193 22)` | Down (badge text `oklch(0.785 0.142 19)`, badge bg `oklch(0.685 0.193 22 / .16)`) |
| `--signal` | `oklch(0.855 0.141 86)` | Degraded / Partially down / Maintenance |
| `--info` | `oklch(0.73 0.159 252)` | klidný informativní stav: modrý odznak (aktivní údržba, dostupné updaty) – text `oklch(0.825 0.102 250)`, bg `oklch(0.73 0.159 252 / .17)` |
| `--becalmed` | `oklch(0.585 0.01 220)` | Paused / Unknown |

### Světlý režim – „sailcloth“ (výchozí pro veřejnou status stránku)

| Token | Hodnota |
|---|---|
| `--deep-water` | `oklch(0.918 0.005 220)` (šedé pozadí aplikace) |
| `--panel` | `oklch(0.962 0.004 220)` (navigace) |
| `--card` (= `--pier`) | `oklch(1 0 0)` (bílý obsahový panel/karty) |
| `--pier-raised` | `oklch(1 0 0)` (+ stín) |
| `--well` | `oklch(0.945 0.006 220)` |
| `--foam` / `--mist` / `--haze` / `--murk` | `oklch(0.198 0.012 220)` / `oklch(0.378 0.014 220)` / `oklch(0.525 0.013 220)` / `oklch(0.665 0.01 220)` |
| `--rope` … `--rope-stronger` | `oklch(0.198 0.012 220 / .10)` / `.16` / `.24` |
| `--buoy` / `--buoy-ink` | `oklch(0.727 0.176 41)` / `oklch(0.215 0.045 47)` (stejné – tlačítko drží kontrast v obou režimech) |
| `--buoy-wash` / `--buoy-text` | `oklch(0.727 0.176 41 / .14)` / `oklch(0.553 0.174 38)` |
| `--afloat` / `--adrift` / `--signal` | `oklch(0.574 0.126 157)` / `oklch(0.585 0.192 24)` / `oklch(0.651 0.132 82)` |
| `--info` / `--info-text` / `--info-wash` | `oklch(0.554 0.178 257)` / `oklch(0.47 0.149 257)` / `oklch(0.554 0.178 257 / .12)` |

Odznaky v navigaci: vždy nejvýše jeden na položku. Červený (`--adrift`) = něco selhává (počet), modrý (`--info`) = jen informace (aktivní údržba, dostupné aktualizace). `0` se nikdy nevykresluje. `--info` se nesmí plést s akcentem `--buoy` ani se žlutým `--signal`.

Pravidla: jeden odstín (modro-zelená hladina, OKLCH hue 220 pro všechny neutrály — `--hue` v `app.css`), mezi povrchy se mění jen světlost; hranice jsou alpha odstíny textové barvy, hloubka vrstvením povrchů (deep-water < panel < card < pier-raised, well zapuštěný do karty) + horní světelná hrana na raised vrstvě. Žádné gradienty. Barva = význam (stav nebo akce), nikdy dekorace. Rozložení ~60/30/10: hladina / molo / bóje + stavy.

## Typografie

- **Onest** (OFL) – UI. **JetBrains Mono** (OFL) – logy, čísla, hashe, časy. Obě jako woff2 **vložené v binárce** (žádné Google Fonts – soukromí, offline).
- Měřítko 1,25 od 14 px: `11 · 12 · 14 · 16 · 18 · 22 · 28`.
- Váhy: 400 / 500 / 600. Hierarchie hlavně vahou a barvou, ne velikostí.
- Nadpis stacku 22/600, tracking −0,015em. Sekce v kartě 13/600. Položka seznamu 14/400 (`--mist`), vybraná 14/500 (`--foam`). Metadata 11–12/400 `--haze`.
- Všechna dynamická čísla `font-variant-numeric: tabular-nums`. Hero číslo (uptime) mono 22/500 s jednotkou 13 `--haze`.
- `text-wrap: balance` nadpisy, `pretty` texty, `-webkit-font-smoothing: antialiased`.

## Prostor, tvar, hloubka

- Základní jednotka **4 px**. Mezera mezi kartami 10. Vnitřek karty (`card-pad`) 14. Řádek stacku 28 px, řádek menu nastavení 30 px, host jeden kompaktní řádek (min. 44 px).
- **Rádiusy:** 6 malé ovládací prvky · 8 tlačítka, inputy, položky seznamu · 10 karty · 14 shell a modální okna · 999 jen stavové badge. Vnořené prvky: vnější = vnitřní + padding.
- **Hloubka:** posuny povrchů + 1px ring (`box-shadow: 0 0 0 1px var(--rope)`), v tmavém režimu žádné vržené stíny. V tmavém ring + jemný stín `0 1px 3px …/.4`; ve světlém ring + `0 1px 2px -1px …/.08, 0 3px 8px …/.06`. Popover o úroveň výš než rodič.
- **Rozložení:** postranní seznam stacků **200 px** (`--sidebar`, pozadí `--panel`), horní lišta jeden kompaktní řádek, menu nastavení jeden sloupec 188 px s ikonami a malými nadpisy sekcí, detail fluidní. Pod 768 px: seznam je samostatná obrazovka, detail se otevírá přes něj.

## Podpis: pásek sond (Soundings strip)

- Každá kontrola = svislý tik **5 px široký, mezera 3 px, rádius 3 px**, výška 14–22 px podle latence (normalizováno na stack), barva podle stavu.
- **Deploy kotva:** tik 3 px široký, plná výška 26 px, `--buoy`; hover ukáže commit, autora, čas. Stejné kotvy pro rollback a auto-update.
- Údržba: tiky `--signal` se sníženou výškou (10 px).
- Pásek je vždy vedle hero čísla uptime; pod ním legenda (up / down / deploy) 11 px.
- Výskyty podpisu: detail stacku, položka seznamu (mini verze 3 px tiky, posledních 24), status stránka, alert notifikace (náhled jako obrázek – roadmap), Logbook (kotvy odpovídají záznamům).

## Komponenty

| Komponenta | Míry a pravidla |
|---|---|
| **Stack list item** | 28 px výška (42 px na dotykových šířkách), rádius 8, padding 0 × 8, stavová tečka 8 px + název + počet běžících služeb `running/total` vpravo (částečný běh `--signal-text`). Vybraná: `--buoy-wash`, text 500. Hover: `--rope` pozadí. |
| **Status badge** | pill 999, výška 20, 12/500, padding 0 × 8, tónové pozadí stavu + text stavu. Vždy text (Up / Down · exit 137 / Maintenance), stav nikdy jen barvou. |
| **Button primary** | `--buoy` / `--buoy-ink`, 13/500, padding 0 × 11, rádius 8, výška 30 (`.btn-sm` 26). **Max. jeden na pohled.** |
| **Button secondary** | průhledné, ring `--rope-stronger`, text `--mist`. |
| **Button ghost** | bez ringu, hover `--rope`. Nebezpečné akce (Down, Delete) jsou secondary s textem `--adrift` a vždy s potvrzením. |
| **Input / search** | `--well`, rádius 8, výška 34 (hledání v sidebaru 28), tab 30, focus ring 2 px `--buoy` + 4 px `--buoy-wash`. |
| **Stack header** | název 22/600, pod ním badge + doba v mono 12 `--haze`; akce vpravo (secondary Logs, primary podle kontextu: Deploy / Roll back). |
| **Logbook** | karta; řádek: čas mono 12 `--murk`, typ (deploy `--buoy-text`, alert `oklch(0.762 0.142 19)`, audit `--mist`), popis. Řádková výška 1,85. Filtr podle typu. |
| **Log viewer** | `--well`, mono 12/1,7, čas `--murk`, název kontejneru `--haze`; zvýraznění shody `--buoy-wash`. Žádná animace přírůstků; auto-scroll se zastaví při ručním scrollu („Jump to latest“). |
| **Compose editor** | `--well`, mono 13, gutter `--murk`; chyba validace = podtržení `--adrift` + řádek v panelu pod editorem. |
| **Host switcher** | v hlavičce postranního panelu; host offline = šedá tečka `--becalmed` + „last seen“. |

## Stavy (vždy navržené)

- **Prázdno:** pozvánka, ne omluva („Add your first stack“ + akce Create stack / Scan folder).
- **Načítání:** skeleton ve tvaru obsahu (tiky v `--rope-strong`), žádné spinnery přes celou stránku.
- **Chyba:** co se stalo + co dělat; žádné surové výjimky.
- **Read-only stack** (mimo adresář Moorage): zámek + vysvětlení, akce skryté, ne disabled.
- Interaktivní prvky: default, hover, active (`scale(.97)`), focus-visible, disabled jen výjimečně (s důvodem).

## Pohyb

- 150–200 ms, `cubic-bezier(0.23, 1, 0.32, 1)`; jen `transform` a `opacity`.
- Bez animace: přepínání stacků v seznamu, příkazová paleta, proud logů, nové tiky (jen se objeví).
- Popovery z místa spouštěče od `scale(.95)`; modály střed. `prefers-reduced-motion` respektováno.

## Ikony

Tabler Icons (outline, MIT) jako SVG sprite v binárce, 16 px v textu, 14 px v tlačítkách. Logo: kotva na `--buoy` čtverci (rádius 7).

## Mimo systém (záměrně)

- Žádné grafy CPU/RAM s výplní a gradienty – sparkline 1,5 px čára `--mist`.
- Žádné karty metrik v mřížce „ikona-číslo-popisek“; přehled hostu = seznam stacků se stavem.

## Texty a i18n

- UI texty shellu, navigace a sdílených komponent jdou přes i18n vrstvu (`web/src/lib/i18n/`): katalog `en.ts` je zdroj pravdy pro klíče, `t('nav.home')` překládá s fallbackem na angličtinu, plurály přes `Intl.PluralRules`. Angličtina je zatím jediný jazyk; další se přidá katalogem + `registerLocale` bez zásahu do komponent (postup v hlavičce `index.svelte.ts`). Nové stránky převádět stejným vzorem, data ze serveru se nepřekládají.
