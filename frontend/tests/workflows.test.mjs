import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import ts from 'typescript'
import { compileModule } from 'svelte/compiler'
import * as client from 'svelte/internal/client'

// Compile the real store with Svelte's runes and substitute the desktop bridge.
function load(file, bridge = {}) {
  const source = readFileSync(new URL('../src/lib/' + file, import.meta.url), 'utf8')
  const transpile = (source, module) => ts.transpileModule(source, {
    compilerOptions: { target: ts.ScriptTarget.ES2022, module },
  }).outputText
  const js = transpile(source, ts.ModuleKind.ESNext)
  const compiled = file.endsWith('.svelte.ts') ? compileModule(js, { filename: file }).js.code : js
  const exports = {}
  const require = name => {
    if (name === 'svelte/internal/client') return client
    if (name.endsWith('/models')) return { store: { Message: { createFrom: x => x } } }
    return bridge
  }
  new Function('require', 'exports', transpile(compiled, ts.ModuleKind.CommonJS))(require, exports)
  return exports
}

function chats(bridge) {
  return load('stores/chats.svelte.ts', {
    setActiveChat: async () => {}, archivedCount: async () => 0,
    getChat: async () => null, ...bridge,
  }).chatsStore
}

test('logout discards deferred lists and queued sends', async () => {
  const list = Promise.withResolvers()
  let sent = 0
  const s = chats({ getChats: () => list.promise, sendMessage: async () => sent++ })
  s.activeChatId = 'chat'
  s.selfJID = 'first'
  const loading = s.reloadChats()
  const queued = s.sendText('private')
  s.reset()
  list.resolve([{ id: 'old' }])
  await loading
  assert.equal(await queued, false)
  assert.equal(sent, 0)
  assert.equal(s.chats.length, 0)
})

test('deep revocation, expired row and dependent quote update by ID', async () => {
  const s = chats({ getMessage: async (_, id) => id === '2' ? null : {id, timestamp: +id, deleted: id === '1', body: ''} })
  s.activeChatId = 'chat'
  s.markActiveChatRead = async () => {}
  s.messages = Array.from({ length: 75 }, (_, i) => ({id: String(i), timestamp: i, body: 'old'}))
  s.messages[70].replyToId = '1'
  await s.handleIncomingMessage('chat', '1')
  assert.equal(s.messages[1].deleted, true)
  assert.equal(s.messages[70].replyToId, undefined)
  await s.handleIncomingMessage('chat', '2')
  assert.equal(s.messages.length, 74)
})

test('retry keeps original file, caption, reply and target', async () => {
  const calls = []
  const done = Promise.withResolvers()
  const s = chats({
    prepareAttachment: async (_, chat, file) => { calls.push([chat, file.name]); return 'new' },
    confirmAttachment: async (_, caption, reply) => { calls.push([caption, reply]); done.resolve(); return {id: 'new'} },
    cancelAttachment: async () => {},
  })
  s.activeChatId = 'room'
  s.transfers = [{ id: 'old', chat: 'room', phase: 'failed', confirmed: true, controller: new AbortController(),
    caption: 'description', reply: 'original', file: new File(['x'], 'a.txt') }]
  s.retryTransfer(s.transfers[0])
  await done.promise
  assert.deepEqual(calls, [['room', 'a.txt'], ['description', 'original']])
})

test('identity refreshes on pairing and dismissed previews stay dismissed', async () => {
  let status, call
  const bridge = new Proxy({
    onConnectionStatus: fn => { status = fn; return () => {} },
    getSelfJID: async () => 'new', getSelfIDs: async () => ['new'],
    getChats: async () => [], archivedCount: async () => 0, setActiveChat: async () => {},
    sendMessage: async (...args) => { call = args },
  }, { get: (target, name) => target[name] ?? (() => () => {}) })
  const s = load('stores/chats.svelte.ts', bridge).chatsStore
  const cleanup = s.init()
  s.reset()
  status({state: 'online'})
  await new Promise(resolve => setImmediate(resolve))
  assert.equal(s.selfJID, 'new')
  s.activeChatId = 'room'
  await s.sendText('https://example.org', '', false)
  assert.deepEqual(call, ['room','https://example.org','','new',false])
  cleanup()
})

test('network consent starts closed while preferences are loading', async () => {
  const pending = Promise.withResolvers()
  const { settingsStore } = load('stores/settings.svelte.ts', {
    onSettingsChanged: () => () => {}, getSettings: () => pending.promise,
  })
  settingsStore.init()
  assert.equal(settingsStore.linkPreviews, false)
  pending.resolve({linkPreviews: false})
  await pending.promise
  assert.equal(settingsStore.linkPreviews, false)
})

test('clean copy preserves video parameters and fragments', () => {
  const { cleanLink } = load('utils/link.ts')
  assert.equal(cleanLink('https://youtube.com/watch?v=abc&index=3&cc=1&si=X#part'),
    'https://youtu.be/abc?index=3&cc=1#part')
})

test('shortLinkText strips scheme, www, queries, and fragments', () => {
  const { shortLinkText } = load('utils/link.ts')
  assert.equal(
    shortLinkText('https://youtube.com/shorts/qat-rNVuVZM?is=903p7CkvE1wGscRo'),
    'youtube.com/shorts/qat-rNVuVZM',
  )
  assert.equal(
    shortLinkText('https://www.youtube.com/watch?v=abc&si=123&t=45#sec'),
    'youtu.be/abc',
  )
  assert.equal(
    shortLinkText('https://example.com/very/long/path/with/many/segments/that/exceeds/limit?foo=bar'),
    'example.com/very/long/path/w…xceeds/limit',
  )
})
