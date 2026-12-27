package tagging

import (
	"strings"

	"github.com/mihaitom/beacon/library/internal/store"
)

// SkippedSwap: a file stayed, or went back, because a song of those that
// swap places could not be moved.
const SkippedSwap = "swap"

// ring says which moves only make sense together: those of songs that swap
// places, from the first stepping aside to its taking the last one's place.
type ring struct {
	id    int    // from 1, 0 for a move of its own
	aside string // the name stepped aside to, without extension
}

// ringsOf finds them by the song that is moved twice. An undo has them too,
// the other way round, with what lies beside a song before it.
func ringsOf(moves []FileMove) []ring {
	out := make([]ring, len(moves))
	first := map[string]int{}
	n := 0
	for k, m := range moves {
		if m.SongID == "" {
			continue
		}
		i, twice := first[m.SongID]
		first[m.SongID] = k
		if !twice || moves[i].To == "" || moves[i].To != m.From {
			continue
		}
		n++
		r := ring{id: n, aside: stem(m.From)}
		for i > 0 && moves[i-1].SongID == "" && r.at(moves[i-1].To) {
			i--
		}
		for k+1 < len(moves) && moves[k+1].SongID == "" && r.at(moves[k+1].From) {
			k++
		}
		for ; i <= k; i++ {
			out[i] = r
		}
	}
	return out
}

// at: a file is the song that stepped aside, or beside it.
func (r ring) at(file string) bool {
	return r.id > 0 && strings.HasPrefix(file, r.aside+".")
}

// swapped are the files of a ring moved so far.
type swapped struct {
	ring  ring
	files []store.TagChangeFile
	// broken: it went back, and the rest of it stays.
	broken bool
}
