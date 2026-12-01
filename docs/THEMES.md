# Themes

A theme is data in `web/src/themes.ts`:

```ts
{
  id: "night-shift",
  name: "Night Shift",
  scheme: "dark",          // browser UI hints
  pieces: "cyber",         // a set from pieceArt.ts
  accents: [{ id: "lime", name: "Lime", value: "#C8FF2E", ink: "#07070B" }, …],
  tokens: { "--bg": "#07070B", "--sq-light": "#2A2A3B", … }
}
```

- **Tokens** are CSS custom properties. Components only use tokens, so a new theme never touches CSS. A unit test checks that every theme defines exactly the same token keys.
- **`var(--accent)`** can be used inside tokens. That's how Pop Block's dark squares follow the chosen accent.
- **Piece sets** live in `pieceArt.ts` as 45×45 SVG fragments. Shapes take their fill and stroke from `--piece-w-*` / `--piece-b-*`, and detail lines use `currentColor` (`--piece-*-detail`). To add a set, add six shapes and point a theme at it.
- **Seasons**: the `SEASONS` table maps a start date to a theme and accent. Edit it to change the year's calendar; "Follow the season" picks it up within the hour.

## Ideas for later seasonal drops

- A holiday accent on Night Shift (red and green circuit lines on black pieces).
- A "Paper" theme for printing and e-ink, with plain glyphs and no shadows.
- Board textures: each theme already paints squares from `--sq-light` and `--sq-dark`, so a CC0 texture (ambientCG, Poly Haven) can be added as a `background-image` token.
