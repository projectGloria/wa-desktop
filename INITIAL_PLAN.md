# Project: wa-desktop, a fast, lightweight, personal WhatsApp desktop client

## Goal
Build a personal WhatsApp desktop client for Windows (Linux/macOS later) that is dramatically lighter and faster than the official app. Single user, personal use, not for distribution. Priorities, in order: speed, low RAM, low binary size, then features.

## Stack (fixed, don't substitute)
- Backend: Go (latest stable) + whatsmeow (go.mau.fi/whatsmeow), the unofficial multi-device WhatsApp library
- Shell: Wails v2 (system WebView2, no bundled browser)
- Frontend: Svelte 5 (runes) + TypeScript + Vite. If the Wails template ships older Svelte, upgrade it first and confirm the build works before anything else.
- Storage: SQLite via modernc.org/sqlite (pure Go, no CGo, so no gcc needed on Windows). One DB file for whatsmeow's session store, one for my own message cache. Use WAL mode.
- No UI component library, no Tailwind, no heavy dependencies. Plain CSS with CSS variables (dark theme default). Every dependency must be justified.

## Non-negotiable rules for how you work
1. **Do not guess APIs.** whatsmeow changes often (e.g. many functions now require `context.Context`). Pin the version in go.mod, then read the actual source or pkg.go.dev docs for that version before calling anything. Same for Wails v2 runtime APIs. If you're unsure, look it up or tell me.
2. **Work in phases.** Finish one phase, make sure `wails build` succeeds, tell me what to test, then stop and wait for my confirmation before the next phase. Never dump the whole app at once.
3. **Compile after every meaningful change.** Run `go build ./...`, `go vet ./...`, and the frontend type-check (`svelte-check`). Fix all errors and warnings before reporting.
4. **No placeholder code.** No "TODO implement later" stubs in finished phases, no fake data left in, no silently swallowed errors. Log errors with context.
5. **Keep it small.** Prefer the standard library. Don't add abstractions, interfaces or layers I didn't ask for. If a file passes ~300 lines, split it.
6. **Be honest.** If something isn't possible with whatsmeow (calls, certain newer features), say so instead of faking it.

## Architecture
- Go owns all WhatsApp logic and all data. The frontend is a dumb view: it never talks to WhatsApp, only to Go via Wails bindings and events.
- Pipeline: `whatsmeow event → handler → write to my SQLite → emit a small Wails event → frontend queries Go for the data it needs`. The UI never renders directly from raw whatsmeow events.
- Wails events carry IDs/small payloads only. Frontend pulls data through bound Go methods (paginated). Never push huge arrays over the bridge.
- Suggested layout:
  ```
  /app.go, main.go        Wails entry + bound methods
  /internal/wa/           whatsmeow client, event handlers, send/receive, QR/pairing
  /internal/store/        my SQLite schema, queries, migrations
  /internal/media/        download, decrypt, thumbnail cache on disk
  /frontend/src/lib/      components, stores, api wrapper around Wails bindings
  ```
- Schema (own DB): `chats`, `messages` (indexed on chat_id + timestamp DESC), `contacts`, `media` (path, mime, size, status). Use cursor-based pagination (before timestamp), never OFFSET.
- Graceful shutdown: disconnect the client cleanly, close DBs, flush writes.

## Performance requirements (these are the point of the project)
- Cold start to visible UI under 1 second; the UI must be usable before the WhatsApp connection finishes.
- Chat list and message view MUST be virtualized (only render visible rows, variable row height, anchor scroll position when older messages load above).
- Load the last ~50 messages per chat instantly from the local cache, fetch older on scroll.
- Media is lazy: download only when visible or clicked; thumbnails first; cache on disk; never hold full media in memory or send base64 blobs through the bridge. Serve local media via a Wails asset handler URL instead.
- Idle CPU must be about 0%. No polling loops, no setInterval spam, no unnecessary reactivity. Use events.
- Target: under ~80 MB RAM idle with a normal account, binary under ~25 MB. Report measured numbers at the end of each phase.

## Phases
**Phase 0, Scaffold.** `wails init -t svelte-ts`, upgrade to Svelte 5 if needed, pin versions, set up the folder layout, dark theme variables, a frameless or clean window with custom title bar (optional, ask me), `.gitignore` (exclude DB files, session data). Confirm `wails dev` and `wails build` work.

**Phase 1, Login & session.** whatsmeow client with SQLite session store. First run: generate QR in Go, send to frontend via event, render it. Handle QR refresh/timeout. Subsequent runs: auto-reconnect with the stored session. Connection state indicator (connecting / online / offline / logged out). Logout button that properly unlinks the device.

**Phase 2, Data pipeline.** Event handlers for messages, history sync, receipts, presence, push names. Persist into my own schema. Handle history sync efficiently (batch inserts in transactions, don't block the UI).

**Phase 3, Chat list + message view (text only).** Virtualized chat list sorted by last activity with unread counts, last message preview, timestamps. Virtualized message view, bubbles, date separators, grouped consecutive messages, reply/quote rendering. Keyboard navigation (up/down, Ctrl+K quick switch between chats).

**Phase 4, Sending.** Text input (multiline, Shift+Enter newline, Enter send), optimistic UI with sent/delivered/read ticks, typing indicator in/out, mark as read when the chat is open and window focused, reply-to-message.

**Phase 5, Media.** Images, video thumbnails, voice notes (playback with waveform optional), documents, stickers. Download-on-demand with progress, disk cache with a size limit. Sending images/files (drag-and-drop + paste from clipboard).

**Phase 6, Desktop integration.** Native notifications (with sender + preview, click to open chat), system tray with unread badge, start minimized to tray, single-instance lock, global show/hide hotkey, remember window size/position.

**Phase 7, Polish.** Search (local FTS5 over messages), group info + participants, mute/archive/pin, message deletion/"delete for me", reactions, settings (theme, notification toggle, cache size limit, clear cache).

## Out of scope
Voice/video calls, Status/Stories, Channels, Communities, multi-account, cloud sync. Don't touch these.

## Known risks (handle, don't ignore)
- This is an unofficial client and violates WhatsApp's ToS; keep the account usage human-like: no bulk sending, no automation, no spamming the server with unnecessary requests on startup.
- Protocol changes can break it; keep whatsmeow updates isolated to `/internal/wa` so upgrades are easy.
- Never log message contents or session keys; never commit DB files.

## Output format for each phase
1. A short plan (max 10 lines) before coding.
2. Code changes.
3. Build/test results (actual command output summary, not "should work").
4. What I should manually test, as a short checklist.
5. Measured RAM/CPU/binary size where relevant.
Then stop and wait for me.

Start with Phase 0 only.