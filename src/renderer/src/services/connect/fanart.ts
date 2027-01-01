import { fetchConnect } from './http'
import { fanartImageUrl } from './fanartImageUrl'

/** The artist images Fanart.tv has, already picked down to one of each kind
 * by the backend (connect/core/fanart.py) — see that module for how the
 * candidates are chosen and why a lookup failure comes back as null. */
export interface ArtistArt {
  /** A wide banner (roughly 1000×185) for the artist hero. */
  banner: string | null
  /** A full-width background image for the artist page. */
  background: string | null
  /** Every background candidate, best first, the shown `background` among
   * them — so a caller can offer another one without a second lookup. */
  backgrounds: string[]
  /** The artist's logo, transparent where Fanart.tv has one. */
  logo: string | null
}

function proxied(art: ArtistArt): ArtistArt {
  return {
    banner: art.banner ? fanartImageUrl(art.banner) : null,
    background: art.background ? fanartImageUrl(art.background) : null,
    backgrounds: (art.backgrounds ?? []).map((url) => fanartImageUrl(url)),
    logo: art.logo ? fanartImageUrl(art.logo) : null,
  }
}

// The background and logo each artist was shown with this session, by name,
// or by MusicBrainz id where that is what the artist was asked for with.
// connect picks at random on every lookup, which on its own would give the
// artist page, the album page and Now Playing three different photos of the
// same artist; this keeps one until the next launch, or until someone steps
// to another (rememberBackground).
const shown = new Map<string, { background: string | null; logo: string | null }>()

/** `null` means there is nothing to show: no Fanart.tv key, an artist
 * MusicBrainz could not resolve, or one Fanart.tv does not have. The URLs
 * come back routed through connect (see fanartImageUrl), so callers use them
 * directly. `mbid` only for an artist who shares the name with another (the
 * library store's namesakeMbid()): connect finds the rest by name. */
export async function getArtistArt(name: string, mbid?: string): Promise<ArtistArt | null> {
  const key = mbid ?? name
  const params = new URLSearchParams({ name, ...(mbid && { mbid }) })
  const data = await fetchConnect<{ art: ArtistArt | null }>(`/fanart/artist?${params.toString()}`)
  if (!data.art) return null
  const art = proxied(data.art)
  const previous = shown.get(key)
  if (previous?.background && art.backgrounds.includes(previous.background)) {
    art.background = previous.background
  }
  if (previous?.logo && art.logo) art.logo = previous.logo
  shown.set(key, { background: art.background, logo: art.logo })
  return art
}

/** The Fanart.tv URL of the background `name` is shown with, as Fanart.tv
 * serves it - not routed through connect, so without this app's token. For
 * party mode, whose guests fetch it under their own credential. */
export function shownBackgroundSource(name: string, mbid?: string): string | null {
  const proxiedUrl = shown.get(mbid ?? name)?.background
  return proxiedUrl ? fanartSource(proxiedUrl) : null
}

/** A connect-routed Fanart.tv URL (fanartImageUrl) back to Fanart.tv's own,
 * without this app's token. */
export function fanartSource(proxiedUrl: string): string | null {
  try {
    return new URL(proxiedUrl, window.location.origin).searchParams.get('url')
  } catch {
    return null
  }
}

/** Records that `name` is now shown with `background` - the cycle buttons'
 * pick, so the next page for the same artist keeps it. */
export function rememberBackground(name: string, background: string, mbid?: string): void {
  const key = mbid ?? name
  const previous = shown.get(key)
  shown.set(key, { background, logo: previous?.logo ?? null })
}

/** The background after `current` in `backgrounds`, wrapping round - what
 * a cycle button steps to. Null when there is nothing else to show. */
export function nextBackground(backgrounds: string[], current: string | null): string | null {
  if (backgrounds.length < 2) return null
  const index = current ? backgrounds.indexOf(current) : -1
  return backgrounds[(index + 1) % backgrounds.length] ?? null
}

/** Forgets every artist's shown images - for tests, which share this
 * module across cases. */
export function forgetShownArt(): void {
  shown.clear()
}

/** One Fanart.tv image connect has already downloaded, with the names its
 * artist is known by (in whatever case connect stored them). */
export interface StoredImage {
  url: string
  artists: string[]
}

/** Fanart.tv images of one kind connect has already downloaded - for every
 * artist, or only for `artists` (a genre's) - routed through connect like
 * every other Fanart.tv image. Asks nobody but connect: see its
 * core/fanart.py's stored_images(). */
export async function getStoredImages(
  kind: 'background' | 'banner',
  artists?: string[],
): Promise<StoredImage[]> {
  const data = await fetchConnect<{ images: StoredImage[] }>('/fanart/stored-images', {
    method: 'POST',
    body: { artists: artists ?? null, kind },
  })
  return data.images.map((image) => ({ ...image, url: fanartImageUrl(image.url) }))
}

/** An artist's photo behind the login page, and the artist's logo. */
export interface LoginBackdropImage {
  url: string
  logo: string | null
}

/** The pictures behind the login page, and whether connect is still fetching
 * more (see its core/login_backdrops.py). Needs no login. */
export async function getLoginBackdrops(): Promise<{
  images: LoginBackdropImage[]
  more: boolean
}> {
  const data = await fetchConnect<{ images: LoginBackdropImage[]; more: boolean }>(
    '/fanart/login-backdrops',
  )
  const images = data.images.map(({ url, logo }) => ({
    url: fanartImageUrl(url),
    logo: logo ? fanartImageUrl(logo) : null,
  }))
  return { images, more: data.more }
}
