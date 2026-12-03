# Company skin example ("Acme")

A brand package turns the private **custom skin** (skin id `company`) into your own corporate design: colours,
corner radius, house font, logos, favicon and app icon – without code changes. This folder is a complete package
for the fictional brand "Acme" (all files are original and free to reuse).

## Upload

1. Zip the files (not the folder – a single top-level folder is accepted too):
   ```bash
   cd examples/company-skin && zip -X acme-skin.zip skin.json *.svg *.png
   ```
2. As a **super admin**: Admin → Tenants → open the tenant → *Brand package* → *Upload ZIP*.
3. Select the skin *Acme* (the custom skin shows the brand name) as the tenant's default skin, or allow it in the
   skin list so players can choose it.

*Download* returns the stored (normalized) package for editing; *Remove* deletes it – tenants using the custom skin
then see their fallback skin until a new package is uploaded. Packages travel with tenant backup/restore.

## skin.json

Everything except `name` is optional; missing values fall back to the TeamGuess default skin.

| Key | Meaning |
|---|---|
| `version` | Format version, `1` |
| `name` | Brand name (skin picker label, logo alt text), max. 60 characters |
| `logo.light` / `logo.dark` | Logo for light / dark mode (SVG, PNG, JPEG or WebP); one is enough |
| `favicon` | Browser tab icon (SVG or PNG); an SVG may adapt to dark mode via `prefers-color-scheme` |
| `icon` | App icon for the installed web app (square PNG, at least 192 px) |
| `font.family` / `font.file` | House font (WOFF2, WOFF, TTF or OTF; variable fonts cover weights 100–900) |
| `radius` | Corner radius in px (0–24, default 12; buttons get ⅔ of it) |
| `heroStyle` | `"band"`: start page card in the paper colour with a gradient band on top; `"gradient"` (default): card filled with the gradient |
| `gradient` | Brand gradient, 2–6 colours: bands, active switches, org chart / family tree accents |
| `light` / `dark` | Colours per mode, see below |

Colour keys (per mode): `primary`, `primaryText` (text on primary buttons), `secondary`, `success`, `error`,
`warning`, `info`, `background` (page), `paper` (cards, bars), `text`, `textSecondary`, `divider`, `textGradient`
(2–6 colours for gradient headlines), `heroBg`, `heroFg`, `heroButtonBg`, `heroButtonFg`, `heroChip`, `chipBg`,
`chipFg`, `panelBg`, `panelFg`.

Colours must be `#rgb`, `#rgba`, `#rrggbb`, `#rrggbbaa`, `rgb(r, g, b)` or `rgba(r, g, b, a)`.

## Validation

Uploads are checked strictly (`backend/internal/brand`):

- unknown keys in `skin.json`, invalid colours or font names are rejected;
- only flat file names and the types above; the content must match the extension; unreferenced files are dropped;
- SVGs must be plain drawings: no scripts, event handlers, `foreignObject`, entity declarations, external links or
  CSS imports (links only to `#fragments` or embedded raster images);
- size: ZIP ≤ 4 MB, all files ≤ 3 MB together, one file ≤ 2 MB.

The assets are served publicly (they also style the login page, the lobby screen and the app manifest) under a
versioned URL `/api/brand/<tenant>/<version>/<file>` with a sandboxing Content-Security-Policy.
