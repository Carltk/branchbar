package main

// The lane layout: the same idea as `git log --graph`. Walking commits newest
// first, each lane holds the hash it is waiting for. A commit takes the lane
// waiting for it (or a free one, if nothing is: a branch tip), every other
// lane waiting for it ends there, its first parent continues in its lane and
// each further parent joins the lane already waiting for it or starts one.
//
// Lanes keep their index for their whole life, so a lane that passes a row
// is a straight vertical line; only forks and merges bend.

// Pos is a height within a row.
type Pos int

const (
	Top Pos = iota
	Mid
	Bot
)

// Seg is one line drawn inside one row, between two lanes.
type Seg struct {
	From, To int
	Y0, Y1   Pos
	Color    int
}

type Row struct {
	Commit
	Col   int // the lane the commit's dot sits in
	Color int
	Segs  []Seg
	Width int // lanes in use across this row
}

// Layout lays out commits given newest first in topological order. It
// returns the rows and the widest row's lane count.
func Layout(commits []Commit) ([]Row, int) {
	var lanes []string // hash each lane waits for; "" is free
	var colors []int
	next := 0
	newColor := func() int { c := next; next++; return c }
	free := func(skip int) int {
		for i, h := range lanes {
			if h == "" && i != skip {
				return i
			}
		}
		lanes = append(lanes, "")
		colors = append(colors, 0)
		return len(lanes) - 1
	}

	rows := make([]Row, 0, len(commits))
	widest := 0
	for _, c := range commits {
		col := -1
		for i, h := range lanes {
			if h == c.Hash {
				col = i
				break
			}
		}
		if col < 0 { // nothing waits for it: a branch tip
			col = free(-1)
			colors[col] = newColor()
		}
		r := Row{Commit: c, Col: col, Color: colors[col]}
		width := len(lanes)

		// Lines coming in from the row above.
		for i, h := range lanes {
			switch {
			case h == "":
			case h == c.Hash:
				r.Segs = append(r.Segs, Seg{From: i, To: col, Y0: Top, Y1: Mid, Color: colors[i]})
			default:
				r.Segs = append(r.Segs, Seg{From: i, To: i, Y0: Top, Y1: Bot, Color: colors[i]})
			}
		}
		for i, h := range lanes {
			if h == c.Hash && i != col {
				lanes[i] = ""
			}
		}

		// Lines going out to the parents.
		if len(c.Parents) == 0 {
			lanes[col] = ""
		} else {
			lanes[col] = c.Parents[0]
			r.Segs = append(r.Segs, Seg{From: col, To: col, Y0: Mid, Y1: Bot, Color: colors[col]})
			for _, p := range c.Parents[1:] {
				k := -1
				for i, h := range lanes {
					if h == p && i != col {
						k = i
						break
					}
				}
				if k < 0 {
					k = free(col)
					lanes[k] = p
					colors[k] = newColor()
				}
				r.Segs = append(r.Segs, Seg{From: col, To: k, Y0: Mid, Y1: Bot, Color: colors[k]})
			}
		}

		for len(lanes) > 0 && lanes[len(lanes)-1] == "" {
			lanes = lanes[:len(lanes)-1]
			colors = colors[:len(colors)-1]
		}
		width = max(width, len(lanes), col+1)
		for _, s := range r.Segs {
			width = max(width, s.From+1, s.To+1)
		}
		r.Width = width
		widest = max(widest, width)
		rows = append(rows, r)
	}
	return rows, widest
}
