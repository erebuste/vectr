# Vectr panel

React panel built with Vite. `npm run build` writes `dist/`, which the Go binary embeds. `dist/` stays out of git except `dist/.gitkeep`, so a fresh clone still compiles and serves "The web panel is not built into this binary."

`npm test` runs Vitest once. The dev server proxies `/api`, `/i`, and `/raw` to `http://localhost:8200`.
