package store

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/mihaitom/beacon/library/internal/smart"
)

// What of a move is new: the other server's state compared with what was
// taken from there before and what the account has here.

// moveInItem is a song, album or artist of the other server found here.
type moveInItem struct {
	kind, ref, id string
	marks         MoveInMarks
}

// matchMoveIn finds what came in the library, notes what is not there, and
// fills songs with the other server's song ids and theirs here.
func matchMoveIn(m *moveInMatcher, in MoveIn, rep *MoveInReport, songs map[string]string) []moveInItem {
	var items []moveInItem
	add := func(count *MoveInCount, ref, id string, marks MoveInMarks, miss MoveInMiss) {
		count.Sent++
		if id == "" {
			if len(rep.Missing) < maxMisses {
				rep.Missing = append(rep.Missing, miss)
			} else {
				rep.MissingMore++
			}
			return
		}
		count.Matched++
		items = append(items, moveInItem{miss.Kind, ref, id, marks})
	}
	for _, x := range in.Songs {
		id := m.song(x)
		if id != "" {
			songs[x.Ref] = id
		}
		add(&rep.Songs, x.Ref, id, x.MoveInMarks, MoveInMiss{Kind: ItemSong, Title: x.Title, Artist: x.Artist, Album: x.Album})
	}
	for _, x := range in.Albums {
		add(&rep.Albums, x.Ref, m.album(x), x.MoveInMarks, MoveInMiss{Kind: ItemAlbum, Title: x.Name, Artist: x.Artist})
	}
	for _, x := range in.Artists {
		add(&rep.Artists, x.Ref, m.artist(x), x.MoveInMarks, MoveInMiss{Kind: ItemArtist, Title: x.Name})
	}
	return items
}

const (
	takenPlaylist = "playlist"
	takenBookmark = "bookmark"
)

// moveInRow is a line of move_in_taken.
type moveInRow struct {
	id            string
	plays, rating int
	starred       bool
	changed       int64
}

// moveInTaken is what came from one server before, by kind and that
// server's id, and what this move adds to it.
type moveInTaken struct {
	before  bool
	rows    map[[2]string]moveInRow
	changed map[[2]string]bool
	gone    map[[2]string]bool
}

func takenFrom(ctx context.Context, tx *sql.Tx, userID, server string) (*moveInTaken, error) {
	t := &moveInTaken{rows: map[[2]string]moveInRow{}, changed: map[[2]string]bool{}, gone: map[[2]string]bool{}}
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM move_in_source WHERE user_id = ? AND server = ?)`,
		userID, server).Scan(&t.before); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT kind, ref, item_id, plays, starred, rating, changed_at
		FROM move_in_taken WHERE user_id = ? AND server = ?`, userID, server)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key [2]string
		var r moveInRow
		if err := rows.Scan(&key[0], &key[1], &r.id, &r.plays, &r.starred, &r.rating, &r.changed); err != nil {
			return nil, err
		}
		t.rows[key] = r
	}
	return t, rows.Err()
}

func (t *moveInTaken) set(kind, ref string, row moveInRow) {
	key := [2]string{kind, ref}
	if old, ok := t.rows[key]; !ok || old != row {
		t.rows[key], t.changed[key] = row, true
	}
}

// renamed are the items whose id is new there but stands for something taken
// before under an id no longer sent, with that older id: a server that reads
// its library in anew may give the same song another id, and its plays must
// not come a second time.
//
// Where several became one song here, which is which is not known: the most
// played go together, so that a count never looks risen when it has not.
func (t *moveInTaken) renamed(items []moveInItem) map[[2]string]string {
	sent := map[[2]string]bool{}
	unknown := map[[2]string][]moveInItem{} // by kind and id here
	for _, x := range items {
		key := [2]string{x.kind, x.ref}
		if _, ok := t.rows[key]; !ok && !sent[key] {
			here := [2]string{x.kind, x.id}
			unknown[here] = append(unknown[here], x)
		}
		sent[key] = true
	}
	old := map[[2]string][]string{}
	for key, row := range t.rows {
		if !sent[key] && key[0] != takenPlaylist && key[0] != takenBookmark {
			here := [2]string{key[0], row.id}
			old[here] = append(old[here], key[1])
		}
	}
	out := map[[2]string]string{}
	for here, xs := range unknown {
		refs := old[here]
		slices.SortFunc(refs, func(a, b string) int {
			return cmp.Or(t.rows[[2]string{here[0], b}].plays-t.rows[[2]string{here[0], a}].plays, strings.Compare(a, b))
		})
		slices.SortFunc(xs, func(a, b moveInItem) int {
			return cmp.Or(b.marks.PlayCount-a.marks.PlayCount, strings.Compare(a.ref, b.ref))
		})
		for i := range min(len(refs), len(xs)) {
			out[[2]string{here[0], xs[i].ref}] = refs[i]
		}
	}
	return out
}

func (t *moveInTaken) save(ctx context.Context, tx *sql.Tx, userID, server string, at int64) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO move_in_source (user_id, server, done_at) VALUES (?, ?, ?)
		ON CONFLICT DO UPDATE SET done_at = excluded.done_at`, userID, server, at); err != nil {
		return err
	}
	for key := range t.gone {
		if _, err := tx.ExecContext(ctx, `DELETE FROM move_in_taken WHERE user_id = ? AND server = ? AND kind = ? AND ref = ?`,
			userID, server, key[0], key[1]); err != nil {
			return err
		}
	}
	for key := range t.changed {
		r := t.rows[key]
		if _, err := tx.ExecContext(ctx, `INSERT INTO move_in_taken (user_id, server, kind, ref, item_id, plays, starred, rating, changed_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO UPDATE SET item_id = excluded.item_id, plays = excluded.plays,
			starred = excluded.starred, rating = excluded.rating, changed_at = excluded.changed_at`,
			userID, server, key[0], key[1], r.id, r.plays, r.starred, r.rating, r.changed); err != nil {
			return err
		}
	}
	return nil
}

// newMarks are the marks to add, by kind and id here. Several items there
// may be one here (the same song in two formats): the plays of all, the
// earliest favourite, the highest rating.
//
//   - Plays: those made there since the last move.
//   - A favourite: one made there since, where there is none here. One taken
//     before and removed here stays removed.
//   - A rating: one given there since, unless the account rated it here.
func newMarks(ctx context.Context, tx *sql.Tx, userID string, items []moveInItem, taken *moveInTaken, take *MoveInChoice, rep *MoveInReport) (map[[2]string]MoveInMarks, error) {
	type found struct {
		MoveInMarks
		ratedBefore int
	}
	renamed := taken.renamed(items)
	fresh := map[[2]string]found{}
	for _, x := range items {
		was, known := taken.rows[[2]string{x.kind, x.ref}]
		if old, ok := renamed[[2]string{x.kind, x.ref}]; ok && !known {
			key := [2]string{x.kind, old}
			was = taken.rows[key]
			taken.gone[key] = true
		}
		key := [2]string{x.kind, x.id}
		f := fresh[key]
		row := was
		row.id = x.id
		plays := max(x.marks.PlayCount, 0)
		if take.Plays || rep.PlaysFromNow {
			if !rep.PlaysFromNow && plays > was.plays {
				f.PlayCount += plays - was.plays
				f.PlayedAt = max(f.PlayedAt, x.marks.PlayedAt)
			}
			// Never less: a count that drops and comes back would be added again.
			row.plays = max(was.plays, plays)
		}
		if take.Favourites {
			if at := x.marks.StarredAt; at > 0 && !was.starred && (f.StarredAt == 0 || at < f.StarredAt) {
				f.StarredAt = at
			}
			row.starred = x.marks.StarredAt > 0
		}
		if rating := clampRating(x.marks.Rating); take.Ratings {
			f.Rating = max(f.Rating, rating)
			f.ratedBefore = max(f.ratedBefore, was.rating)
			row.rating = rating
		}
		fresh[key] = f
		if row.plays > 0 || row.starred || row.rating > 0 || known {
			taken.set(x.kind, x.ref, row)
		}
	}

	type held struct {
		starred bool
		rating  int
	}
	have := map[[2]string]held{}
	rows, err := tx.QueryContext(ctx, `SELECT item_type, item_id, starred_at IS NOT NULL, rating FROM annotation WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key [2]string
		var h held
		if err := rows.Scan(&key[0], &key[1], &h.starred, &h.rating); err != nil {
			return nil, err
		}
		have[key] = h
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := map[[2]string]MoveInMarks{}
	for key, f := range fresh {
		h := have[key]
		if h.starred {
			f.StarredAt = 0
		}
		// The rating here is the account's own unless it is the one taken.
		if h.rating != f.ratedBefore || h.rating == f.Rating {
			f.Rating = 0
		}
		if f.MoveInMarks == (MoveInMarks{}) {
			continue
		}
		out[key] = f.MoveInMarks
		if f.StarredAt > 0 {
			rep.Favourites++
		}
		if f.Rating > 0 {
			rep.Ratings++
		}
		if key[0] == ItemSong && f.PlayCount > 0 {
			rep.Plays += f.PlayCount
			rep.PlayedSongs++
		}
	}
	return out, nil
}

type moveInList struct {
	MoveInPlaylist
	id    string
	songs []string
	rules []byte
}

// newPlaylists are the chosen playlists not taken before. One taken stays as
// it is here, or gone; so does one the account already has here under that
// name with the same songs, in whatever order.
func newPlaylists(ctx context.Context, tx *sql.Tx, userID string, sent []MoveInPlaylist, songs map[string]string, taken *moveInTaken, take *MoveInChoice, rep *MoveInReport) ([]moveInList, error) {
	here, err := playlistsByName(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	var lists []moveInList
	ids := map[string]string{} // the other server's playlist id -> its id here
	var left []string
	for _, p := range sent {
		if row, ok := taken.rows[[2]string{takenPlaylist, p.Ref}]; ok {
			ids[p.Ref] = row.id
			continue
		}
		list := moveInList{MoveInPlaylist: p, id: NewID()}
		for _, ref := range p.Songs {
			if id, ok := songs[ref]; ok {
				list.songs = append(list.songs, id)
			}
		}
		sorted := slices.Sorted(slices.Values(list.songs))
		same := slices.IndexFunc(here[p.Name], func(h moveInList) bool {
			// An earlier move that kept no note of it brought it by this name.
			return rep.PlaysFromNow || slices.Equal(slices.Sorted(slices.Values(h.songs)), sorted)
		})
		if same >= 0 {
			ids[p.Ref] = here[p.Name][same].id
			taken.set(takenPlaylist, p.Ref, moveInRow{id: ids[p.Ref]})
			continue
		}
		if !take.playlist(p.Ref) {
			left = append(left, p.Ref)
			continue
		}
		ids[p.Ref] = list.id
		taken.set(takenPlaylist, p.Ref, moveInRow{id: list.id})
		lists = append(lists, list)
	}
	for i := range lists {
		p := &lists[i]
		done := MoveInListDone{Ref: p.Ref, Name: p.Name, Songs: len(p.songs)}
		if len(p.Rules) > 0 && string(p.Rules) != "null" {
			done.Smart = true
			rules := string(p.Rules)
			// A rule naming a playlist left behind would find nothing here.
			done.AsSongs = slices.ContainsFunc(left, func(ref string) bool {
				return ref != "" && strings.Contains(rules, `"`+ref+`"`)
			})
			// A rule naming another playlist names it by the other server's id.
			for from, to := range ids {
				if from != "" {
					rules = strings.ReplaceAll(rules, `"`+from+`"`, `"`+to+`"`)
				}
			}
			if _, err := smart.Parse([]byte(rules)); err != nil {
				done.AsSongs = true
			}
			if !done.AsSongs {
				p.rules = []byte(rules)
			}
		}
		rep.Playlists = append(rep.Playlists, done)
	}
	return lists, nil
}

func playlistsByName(ctx context.Context, tx *sql.Tx, userID string) (map[string][]moveInList, error) {
	rows, err := tx.QueryContext(ctx, `SELECT p.id, p.name, ps.song_id FROM playlist p
		LEFT JOIN playlist_song ps ON ps.playlist_id = p.id WHERE p.owner_id = ? ORDER BY p.id, ps.position`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]moveInList{}
	for rows.Next() {
		var id, name string
		var song sql.NullString
		if err := rows.Scan(&id, &name, &song); err != nil {
			return nil, err
		}
		lists := out[name]
		if len(lists) == 0 || lists[len(lists)-1].id != id {
			lists = append(lists, moveInList{id: id})
		}
		if song.Valid {
			last := &lists[len(lists)-1]
			last.songs = append(last.songs, song.String)
		}
		out[name] = lists
	}
	return out, rows.Err()
}

// newBookmarks are those set there since the last move, by song here, unless
// the one here is newer.
func newBookmarks(ctx context.Context, tx *sql.Tx, userID string, sent []MoveInBookmark, songs map[string]string, taken *moveInTaken, take *MoveInChoice, rep *MoveInReport) ([]MoveInBookmark, error) {
	if !take.Bookmarks || len(sent) == 0 {
		return nil, nil
	}
	here := map[string]int64{}
	rows, err := tx.QueryContext(ctx, `SELECT song_id, updated_at FROM bookmark WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var at int64
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		here[id] = at
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []MoveInBookmark
	counted := map[string]bool{}
	for _, b := range sent {
		id, ok := songs[b.Song]
		if !ok {
			continue
		}
		// A server that gives no date: once taken, it stays so.
		changed := max(b.Changed, b.Created, 1)
		was, known := taken.rows[[2]string{takenBookmark, b.Song}]
		if known && changed <= was.changed {
			continue
		}
		taken.set(takenBookmark, b.Song, moveInRow{id: id, changed: changed})
		if at, ok := here[id]; ok && at >= changed {
			continue
		}
		here[id] = changed
		b.Song = id
		out = append(out, b)
		if !counted[id] {
			counted[id] = true
			rep.Bookmarks++
		}
	}
	return out, nil
}

type moveInQueue struct {
	songs    []string
	current  int
	position int64
}

// newQueue is the queue there, when there is none here.
func newQueue(ctx context.Context, tx *sql.Tx, userID string, sent *MoveInQueue, songs map[string]string, take *MoveInChoice, rep *MoveInReport) (moveInQueue, error) {
	var q moveInQueue
	if !take.Queue || sent == nil {
		return q, nil
	}
	// The song playing, at its position; when it was not found (or none was
	// named), the start of the first song rather than someone else's place.
	found := false
	for _, ref := range sent.Songs {
		if id, ok := songs[ref]; ok {
			if ref == sent.Current && !found {
				q.current, q.position, found = len(q.songs), sent.Position, true
			}
			q.songs = append(q.songs, id)
		}
	}
	var held bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM play_queue_song WHERE user_id = ?)`, userID).Scan(&held); err != nil {
		return q, err
	}
	if held && len(q.songs) > 0 {
		rep.QueueKept = true
		return moveInQueue{}, nil
	}
	rep.Queue = len(q.songs)
	return q, nil
}

// MovedInPlays are the plays counted here that came from each server the
// account moved in from, by that server's song ids. A server without any is
// there too: it was moved from, only not its plays.
func (s *Store) MovedInPlays(ctx context.Context, userID string) (map[string]map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT s.server, t.ref, t.plays FROM move_in_source s
		LEFT JOIN move_in_taken t ON t.user_id = s.user_id AND t.server = s.server AND t.kind = 'song' AND t.plays > 0
		WHERE s.user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]int{}
	for rows.Next() {
		var server string
		var ref sql.NullString
		var plays sql.NullInt64
		if err := rows.Scan(&server, &ref, &plays); err != nil {
			return nil, err
		}
		if out[server] == nil {
			out[server] = map[string]int{}
		}
		if ref.Valid {
			out[server][ref.String] = int(plays.Int64)
		}
	}
	return out, rows.Err()
}
