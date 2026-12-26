<div align="center">

<img src="wa-desktop.png" width="110" alt="wa-desktop icon" />

# wa-desktop

An unofficial WhatsApp client for Windows with searchable local history, quoted replies, and media sharing.

<img src="https://img.shields.io/badge/Wails-v2-00a884?style=flat-square" alt="Wails v2" />
<img src="https://img.shields.io/github/v/release/projectGloria/wa-desktop?style=flat-square&amp;label=version&amp;color=2b2d34" alt="Latest version" />
<img src="https://img.shields.io/badge/platform-Windows_x64-2b2d34?style=flat-square" alt="Windows x64" />
<img src="https://img.shields.io/github/last-commit/projectGloria/wa-desktop?style=flat-square&amp;color=00a884" alt="Last commit" />

<br /><br />

<img src="docs/assets/banner.svg" alt="wa-desktop for Windows" width="100%" />

<br /><br />

[Features](#features) • [Screenshots](#screenshots) • [How it works](#how-it-works) • [Installation](#installation) • [Usage](#usage) • [Configuration](#configuration) • [Troubleshooting](#troubleshooting)

</div>

## About

Scan a QR code with WhatsApp on your phone to link the desktop app. The Go backend uses whatsmeow to receive messages and stores chat history in SQLite on your PC. A Svelte and TypeScript interface runs inside a Wails desktop window. Search works against the history already synced to that PC.

## Features

- **Quiet catch-up.** Reopen the app after time away to sync missed messages without a stream of desktop notifications. An animated screen shows when sync is in progress.
- **Local message search.** Search across chats or narrow the search to the current conversation.
- **Replies with context.** Quote a message with its sender’s name when available. Media quotes retain their type, and failed sends keep the draft, attachment, and reply target available for retry.
- **Attachments.** Paste an image, drop a file into a chat, or use the attachment picker. Download received media on demand.
- **Chat controls.** Pin a conversation, mute notifications, or archive a chat from the chat list.

## Screenshots

<p align="center">
  <img src="docs/assets/screenshot-main.png" alt="Chat list beside a group conversation with a quoted reply" width="900" />
  <br />
  <em>The desktop interface showing a group reply with fictional sample messages.</em>
</p>

## How it works

```mermaid
flowchart TD
    A["Open wa-desktop"] --> B{"Linked session on this PC?"}
    B -->|"First launch"| C["Scan the QR code with WhatsApp on your phone"]
    B -->|"Already linked"| D["Connect to WhatsApp"]
    C --> D
    D --> E["Receive missed messages and download queued history"]
    E --> F["Save chat history in SQLite"]
    F --> G["Read, search, and reply in the desktop window"]
    G --> H["Download attachments as needed"]
```

## Installation

**Windows installer.** Download the x64 setup executable from the release page, run it, and open wa-desktop. Each release includes a SHA-256 checksum file. [GitHub Releases](https://github.com/projectGloria/wa-desktop/releases/latest)

**Build from source.** From the repository root on Windows, use Go 1.26, Node.js 22 with npm, and the Wails CLI version used by the release workflow. Run the following in PowerShell.

```powershell
go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.1
$env:Path += ";$(go env GOPATH)\bin"
wails build
.\build\bin\wa-desktop.exe
```

For development with frontend hot reload, run `wails dev` from the same directory.

## Usage

1. Open **Linked devices** in WhatsApp on your phone, choose **Link a device**, and scan the QR code shown on your PC. Later launches reuse the saved session.
2. Select a conversation or press **Ctrl+K** to switch chats. Press **Ctrl+Shift+F** to search messages.
3. Press **Enter** to send or **Shift+Enter** for a new line. Select **Reply** on a message to quote it in the composer.

## Configuration

Open **Settings** to change the theme, toggle desktop notifications, start minimized, turn automatic automatic link previews off, or adjust the media cache. Defaults are the dark theme, notifications enabled, a visible window at startup, link previews on, and a 250 MB media cache.

A link preview contacts the linked site when the message appears, so that site can see your IP address. With previews off, each received link has a **Load preview** button instead. Links you type yourself are always previewed.

Preferences are saved in `%APPDATA%\wa-desktop\config.json`. The same folder holds the linked session in `session.db`, message history in `cache.db`, and downloaded files in `media-cache\`.

## Troubleshooting

| Symptom | What to do |
| --- | --- |
| The pairing QR code expired. | Select **Generate new QR** and scan the replacement with your phone. |
| The chat list shows the client is offline. | Restore your network connection and select **Reconnect**. |
| A photo or video failed to download. | Select **Retry** on the attachment. |
| Incoming messages arrive silently. | Check notifications in **Settings** and the chat’s mute setting. Startup catch-up and the conversation you are actively viewing stay quiet. |
