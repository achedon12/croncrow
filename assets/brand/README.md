# Croncrow brand

A crow whose body is a clock face: the project watches every scheduled job, and
says when one is late. Simple geometric shapes, drawn on a 64 × 64 grid, so the
mark still reads at 16 px.

## Colours

| Name | Hex | Use |
|---|---|---|
| Ink | `#16171b` | The silhouette on light backgrounds, dark backgrounds, body text |
| Amber | `#f5a524` | The single accent: the clock hands and eye, buttons, highlights. 8.8:1 on ink |
| Deep amber | `#9a5b00` | Amber for text and links on white (5.4:1); plain amber is too light there (2.0:1) |
| Paper | `#f6f4ef` | The silhouette and text on dark backgrounds |
| Muted | `#a9abb0` | Secondary text on ink (7.8:1) |

One accent only: no second colour, no gradients.

## Files

| File | For |
|---|---|
| `logo.svg` | The mark on light backgrounds (ink crow, amber details) |
| `logo-dark.svg` | The mark on dark backgrounds (paper crow, ink details) |
| `logo-512.png` | The mark as a bitmap, where SVG isn't accepted |
| `wordmark.svg`, `wordmark-dark.svg` | Mark and name, for light and dark backgrounds |
| `favicon.svg` | Browser tab icon: amber crow on an ink tile, readable on light and dark tabs |
| `favicon-32.png` | The same, for browsers without SVG favicons |
| `apple-touch-icon.png` | 180 × 180, full bleed (iOS rounds the corners itself) |
| `icon-maskable.svg` | The installed app's icon for launchers that crop it (Android): full-bleed ink tile, the crow inside the central safe circle |
| `social-preview.png` (`.svg` source) | 1280 × 640, the GitHub repository's social preview and the docs' `og:image` |

The name in the wordmarks and the social preview is set in
[Lato](https://www.latofonts.com/) (SIL Open Font License) Heavy and Bold,
converted to outlines: the SVGs render the same without the font installed.
The name is written in lower case in the wordmark (`croncrow`) and capitalised
in text (Croncrow).

The PNGs are rendered from the SVGs with [resvg](https://github.com/linebender/resvg),
for example:

```bash
npx @resvg/resvg-js-cli --fit-width 32 favicon.svg favicon-32.png
```

The installable app's icons, in `web/public/icons/`, are rendered the same way
(here with `rsvg-convert` from librsvg): `icon-192.png` and `icon-512.png` from
`favicon.svg`, `maskable-192.png` and `maskable-512.png` from
`icon-maskable.svg`, and `badge-96.png` (the small monochrome icon Android shows
in the status bar, only its transparency counts) from `logo.svg`:

```bash
rsvg-convert -w 512 -h 512 icon-maskable.svg -o ../../web/public/icons/maskable-512.png
```

The docs site uses copies of `logo.svg`, `logo-dark.svg`, the favicons and the
social preview, in `docs/public/`: update them there too after a change.

## Usage

- Keep clear space around the mark of at least a quarter of its width.
- Don't recolour the crow beyond the variants above, rotate it, stretch it or
  add effects.
- The mark may be used to refer to the project, in articles, talks, package
  listings and integrations. It is not a sign of endorsement.
