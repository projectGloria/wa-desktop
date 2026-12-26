// Parameters that only tell the site who shared or clicked the link.
const TRACKING = /^(utm_.*|fbclid|gclid|gbraid|wbraid|dclid|msclkid|yclid|ttclid|twclid|igsh|igshid|mc_cid|mc_eid|_hsenc|_hsmi|mkt_tok)$/i
const YOUTUBE_HOSTS = new Set(['youtube.com', 'm.youtube.com', 'music.youtube.com', 'youtu.be'])
const YOUTUBE_VIDEO_PATH = /^\/(watch|shorts\/|live\/|embed\/|playlist)/
const MAX_TEXT = 42

function parse(raw: string): URL | null {
  try {
    return new URL(/^www\./i.test(raw) ? `https://${raw}` : raw)
  } catch {
    return null
  }
}

function bareHost(url: URL): string {
  return url.hostname.replace(/^www\./, '')
}

/** Drops parameters without re-encoding the rest, which some sites are strict about. */
function keepParams(url: URL, keep: (name: string) => boolean): void {
  const kept = url.search.slice(1).split('&').filter((p) => p && keep(p.split('=')[0]))
  url.search = kept.length ? `?${kept.join('&')}` : ''
}

/** The same link without tracking codes. Video start times and anything unknown stay. */
export function cleanLink(raw: string): string {
  const url = parse(raw)
  if (!url) return raw
  const host = bareHost(url)

  if (YOUTUBE_HOSTS.has(host) && (host === 'youtu.be' || YOUTUBE_VIDEO_PATH.test(url.pathname))) {
    keepParams(url, (name) => !TRACKING.test(name) && !['si', 'is', 'feature', 'pp'].includes(name))
    const id = url.searchParams.get('v')
    if (id && url.pathname === '/watch' && host !== 'music.youtube.com') {
      keepParams(url, (name) => name !== 'v')
      return `https://youtu.be/${encodeURIComponent(id)}${url.search}${url.hash}`
    }
    return url.href
  }

  const shareCodes =
    host === 'open.spotify.com' || YOUTUBE_HOSTS.has(host) ? ['si', 'is', 'feature', 'pp']
      : host === 'x.com' || host === 'twitter.com' ? ['s', 't', 'ref_src']
        : []
  keepParams(url, (name) => !TRACKING.test(name) && !shareCodes.includes(name))
  return url.href
}

/** What a link looks like in a message. Strips scheme, www, queries, and fragments. */
export function shortLinkText(raw: string): string {
  const url = parse(cleanLink(raw))
  if (!url) return raw
  const port = url.port ? `:${url.port}` : ''
  const path = url.pathname === '/' ? '' : url.pathname.replace(/\/$/, '')
  const text = `${bareHost(url)}${port}${path}`
  return text.length <= MAX_TEXT ? text : `${text.slice(0, 28)}…${text.slice(-12)}`
}
