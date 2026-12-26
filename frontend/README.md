# wa-desktop frontend

The Windows client embeds a Svelte 5 application built by Vite. Run `wails dev` from the repository root for a desktop window with the Go bridge.

From this directory, run `npm ci` for an initial install. Use `npm test` for the Node workflow tests, `npm run check` for Svelte and TypeScript diagnostics, and `npm run build` to generate the embedded assets. The workflow tests compile the Svelte stores and substitute a local bridge. They require no linked account.

The UI depends on the generated files in `wailsjs/`. After changing exported App methods, regenerate them with Wails from the repository root.
