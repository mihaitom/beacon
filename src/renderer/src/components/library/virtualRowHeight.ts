/** Row heights for the virtualized library lists (AlbumsView, ArtistsView,
 * SongTable), as v-virtual-scroll's item-height.
 *
 * To the pixel, although each row is measured once it is drawn: a row whose
 * estimate was off moves the ones below it, and correcting that while
 * scrolling back up sets the scroll position, which stops a flick on iOS. */

/** AlbumCard, ArtistCard and SongCard alike: the 160px cover, 8px, a title
 * of 20px and a line of 16px. */
const CARD_HEIGHT = 204
/** The card lists' row, .album-card--row and .artist-card--row. */
const LIST_ROW_HEIGHT = 56
/** .letter-divider's label: 0.72rem at a line height of 1.5, in the 64ths of
 * a pixel browsers lay out in. */
const DIVIDER_HEIGHT = 17.265625

/** A divider above list rows, with the padding it has there. */
export const LIST_DIVIDER_HEIGHT = 20 + DIVIDER_HEIGHT + 6

/** One row of cards, its divider included. `gap` is between two rows as well
 * as between a divider and its cards. */
export function cardRowHeight(row: { first: boolean; divider: boolean; gap: number }): number {
  return (row.first ? 0 : row.gap) + (row.divider ? DIVIDER_HEIGHT + row.gap : 0) + CARD_HEIGHT
}

/** One row of the list form, its divider included. */
export function listRowHeight(divider: boolean): number {
  return LIST_ROW_HEIGHT + (divider ? LIST_DIVIDER_HEIGHT : 0)
}
