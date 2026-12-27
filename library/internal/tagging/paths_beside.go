package tagging

import (
	"cmp"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
)

// besides plans what is beside the songs, once their own moves are: what an
// earlier renaming left behind, then what is in the folders they leave. Each
// file then goes right after the last song of its folder, so that a stop
// halfway catches one album, not the covers of all.
func (p *planner) besides(right []string, left []store.LeftBehind) {
	songs := len(p.moves)
	last := map[string]int{} // by folder: the last move of a song out of it
	for i, m := range p.moves {
		if m.SongID != "" {
			for _, d := range scanner.AlbumFolders(path.Dir(m.From)) {
				last[d] = i
			}
		}
	}
	goes, arrived := p.targets()
	p.leftBehind(right, left, goes, arrived)
	p.rest(goes, arrived)

	// after is the move each one follows. One into a place another leaves
	// follows that one too, as planned.
	after := make([]int, len(p.moves))
	freed := map[string]int{}
	for i, m := range p.moves {
		after[i] = i
		if i >= songs {
			after[i] = -1
			if at, known := last[m.with]; known {
				after[i] = at
			}
			for to := strings.ToLower(m.To); to != "."; to = path.Dir(to) {
				if at, known := freed[to]; known {
					after[i] = max(after[i], at)
				}
			}
		}
		freed[strings.ToLower(m.From)] = after[i]
	}
	order := make([]int, len(p.moves))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(after[a], after[b]) })
	moves := make([]FileMove, len(order))
	for i, at := range order {
		moves[i] = p.moves[at]
	}
	p.moves = moves
}

// targets are the folders each folder's songs go to, and every path the
// plan has filled so far.
func (p *planner) targets() (goes map[string]map[string]bool, arrived map[string]bool) {
	goes, arrived = map[string]map[string]bool{}, map[string]bool{}
	albums := map[string]map[string]bool{}
	add := func(to map[string]map[string]bool, key, value string) {
		if to[key] == nil {
			to[key] = map[string]bool{}
		}
		to[key][value] = true
	}
	for _, m := range p.moves {
		arrived[m.To] = true
		if m.SongID != "" {
			add(goes, path.Dir(m.From), path.Dir(m.To))
			add(albums, path.Dir(m.From), m.album)
		}
	}
	// One album split into folders for its discs: what belongs to all of
	// them goes into the folder above.
	for d, to := range goes {
		if len(to) < 2 || len(albums[d]) != 1 {
			continue
		}
		up := map[string]bool{}
		for t := range to {
			if !scanner.IsDiscFolder(path.Base(t)) {
				t = "" // not a disc's: the files stay
			} else {
				t = path.Dir(t)
			}
			up[t] = true
		}
		if len(up) == 1 && !up[""] {
			goes[d] = up
		}
	}
	// What lies above the folders of an album's discs belongs to it too.
	above := map[string]map[string]bool{}
	for d, tos := range goes {
		up := path.Dir(d)
		if goes[up] != nil || !scanner.IsDiscFolder(path.Base(d)) {
			continue
		}
		for to := range tos {
			if scanner.IsDiscFolder(path.Base(to)) {
				to = path.Dir(to)
			}
			add(above, up, to)
		}
	}
	maps.Copy(goes, above)
	return goes, arrived
}

// leftBehind has files an earlier renaming did not get to follow their
// music, which has moved without them: right are the songs that are where
// they belong.
func (p *planner) leftBehind(right []string, left []store.LeftBehind, goes map[string]map[string]bool, arrived map[string]bool) {
	home, songs := map[string]bool{}, map[string]string{}
	for _, s := range right {
		songs[stem(s)] = stem(s)
		for _, d := range scanner.AlbumFolders(path.Dir(s)) {
			home[d] = true
		}
	}
	for _, m := range p.moves {
		if m.SongID != "" {
			songs[stem(cmp.Or(m.origin, m.From))] = stem(m.To)
		}
	}
	stays := map[string]bool{}
	for _, s := range p.stays {
		stays[s.Path] = true
	}
	for _, l := range left {
		if IsMusic(l.Path) || stays[l.Path] {
			continue
		}
		// Lyrics go to their song, whatever else is in the folder.
		if own, there := songOf(songs, l.To); there {
			with := ""
			if songs[own] != own {
				with = path.Dir(own)
			}
			p.moveBeside(l.Path, songs[own]+strings.TrimPrefix(l.To, own), with)
			continue
		}
		at := path.Dir(l.To)
		for at != "." && !home[at] && len(goes[at]) != 1 {
			at = path.Dir(at)
		}
		if at == "." {
			continue
		}
		below := strings.TrimPrefix(l.To, at)
		from, whole := strings.CutSuffix(l.Path, below)
		if !whole {
			from = path.Dir(l.Path)
		}
		// Unless there is music with it, which it may belong to instead.
		if p.tree.hasMusic(from, arrived) || !allGoTo(goes[from], at) {
			continue
		}
		to, with := at, ""
		if !home[at] {
			for t := range goes[at] {
				to, with = t, at
			}
		}
		p.moveBeside(l.Path, to+below, with)
	}
}

// songOf is the song a file is named after, both without extension.
func songOf(songs map[string]string, file string) (string, bool) {
	for name := stem(file); ; name = stem(name) {
		if _, there := songs[name]; there {
			return name, true
		}
		if path.Ext(name) == "" {
			return "", false
		}
	}
}

func allGoTo(goes map[string]bool, dir string) bool {
	for to := range goes {
		if to != dir && (path.Dir(to) != dir || !scanner.IsDiscFolder(path.Base(to))) {
			return false
		}
	}
	return true
}

// rest has what else is in an album's folder follow its songs: where all
// of its music goes to one folder, covers, booklets and scans go too.
func (p *planner) rest(goes map[string]map[string]bool, arrived map[string]bool) {
	// Not twice: lyrics that could not follow their song stay.
	done := maps.Clone(arrived)
	for _, m := range p.moves {
		done[m.To] = true
	}
	for _, s := range p.stays {
		done[s.Path] = true
	}
	for _, d := range slices.Sorted(maps.Keys(goes)) {
		if d == "." || len(goes[d]) != 1 || p.tree.hasMusic(d, arrived) {
			continue
		}
		for to := range goes[d] {
			if to == "." || to == d {
				continue
			}
			for _, f := range p.tree.files(d, func(sub string) bool { return sub == to || goes[sub] != nil }) {
				if !done[f] {
					p.moveBeside(f, path.Join(to, strings.TrimPrefix(f, d+"/")), d)
				}
			}
		}
	}
}
