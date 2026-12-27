package layout

import (
	"slices"
	"testing"

	"github.com/codemodify/blinux/workspace/wsapi"
)

// cover checks the tiles cover area exactly once: every cell in one tile.
func cover(t *testing.T, name string, area wsapi.Rect, rects []wsapi.Rect) {
	t.Helper()
	seen := map[[2]int]int{}
	for _, r := range rects {
		if r.Width <= 0 || r.Height <= 0 {
			t.Fatalf("%s: empty tile %+v", name, r)
		}
		for y := r.Y; y < r.Y+r.Height; y++ {
			for x := r.X; x < r.X+r.Width; x++ {
				seen[[2]int{x, y}]++
			}
		}
	}
	for y := area.Y; y < area.Y+area.Height; y++ {
		for x := area.X; x < area.X+area.Width; x++ {
			if seen[[2]int{x, y}] != 1 {
				t.Fatalf("%s: cell %d,%d covered %d times", name, x, y, seen[[2]int{x, y}])
			}
		}
	}
	if len(seen) != area.Width*area.Height {
		t.Fatalf("%s: tiles reach off the area", name)
	}
}

func TestTileCovers(t *testing.T) {
	area := wsapi.Rect{X: 0, Y: 1, Width: 80, Height: 23}
	for _, layout := range wsapi.Layouts {
		for n := 1; n <= 9; n++ {
			rects := Tile(layout, n, area)
			if len(rects) != n {
				t.Fatalf("%s %d: %d tiles", layout, n, len(rects))
			}
			cover(t, string(layout)+" "+string(rune('0'+n)), area, rects)
		}
	}
}

func TestMain(t *testing.T) {
	rects := Tile(wsapi.Main, 3, wsapi.Rect{Width: 81, Height: 20})
	want := []wsapi.Rect{r(0, 0, 41, 20), r(41, 0, 40, 10), r(41, 10, 40, 10)}
	for i := range want {
		if rects[i] != want[i] {
			t.Fatalf("tile %d: %+v, want %+v", i, rects[i], want[i])
		}
	}
}

func TestGridLastRowWider(t *testing.T) {
	rects := Tile(wsapi.Grid, 5, wsapi.Rect{Width: 90, Height: 20})
	// 3 columns, 2 rows: 3 above, 2 below, wider
	if rects[0].Width != 30 || rects[3].Width != 45 || rects[3].Y != 10 {
		t.Fatalf("grid: %+v", rects)
	}
}

func TestDesk(t *testing.T) {
	workspace := wsapi.Workspace{Layout: wsapi.Columns, Focus: "b", Windows: []wsapi.Window{
		{ID: "a"}, {ID: "f", Floating: true, Rect: wsapi.Rect{X: 70, Y: 20, Width: 30, Height: 10}},
		{ID: "b"}, {ID: "m", Minimised: true},
	}}
	placed := Desk(workspace, 80, 24)
	if len(placed) != 3 || placed[0].Window.ID != "a" || placed[1].Window.ID != "b" || placed[2].Window.ID != "f" {
		t.Fatalf("order: %+v", placed)
	}
	if placed[2].Rect != (wsapi.Rect{X: 50, Y: 14, Width: 30, Height: 10}) {
		t.Fatalf("floating kept on the desk: %+v", placed[2].Rect)
	}
	workspace.Zoomed = true
	placed = Desk(workspace, 80, 24)
	if len(placed) != 1 || placed[0].Window.ID != "b" || placed[0].Rect != (wsapi.Rect{Width: 80, Height: 24}) {
		t.Fatalf("zoomed: %+v", placed)
	}
}

func TestKeep(t *testing.T) {
	if got := Keep(wsapi.Rect{X: -5, Y: -5, Width: 2, Height: 1}, 80, 24); got != r(0, 0, MinWidth, MinHeight) {
		t.Fatalf("small: %+v", got)
	}
	if got := Keep(wsapi.Rect{Width: 200, Height: 100}, 10, 3); got != r(0, 0, 10, 3) {
		t.Fatalf("tiny desk: %+v", got)
	}
	if got := Centred(100, 30, 0.6); got != r(20, 6, 60, 18) {
		t.Fatalf("centred: %+v", got)
	}
}

func r(x, y, width, height int) wsapi.Rect {
	return wsapi.Rect{X: x, Y: y, Width: width, Height: height}
}

func TestSharedBorders(t *testing.T) {
	workspace := wsapi.Workspace{Layout: wsapi.Main, Focus: "a", Windows: []wsapi.Window{{ID: "a"}, {ID: "b"}, {ID: "c"}}}
	placed := Desk(workspace, 80, 24)
	if len(placed) != 3 || placed[2].Window.ID != "a" {
		t.Fatalf("the focused tile is not drawn last: %+v", placed)
	}
	rects := map[string]wsapi.Rect{}
	for _, each := range placed {
		rects[each.Window.ID] = each.Rect
	}
	a, b, c := rects["a"], rects["b"], rects["c"]
	// a's right border is b's and c's left one; b's bottom border is c's top
	if a.X+a.Width-1 != b.X || b.X != c.X || b.Y+b.Height-1 != c.Y {
		t.Fatalf("borders not shared: a %+v b %+v c %+v", a, b, c)
	}
	// the desk's own edges are not passed
	if a.Height != 24 || c.Y+c.Height != 24 || b.X+b.Width != 80 {
		t.Fatalf("past the desk: a %+v b %+v c %+v", a, b, c)
	}
}

// TestStack: the focused window takes the room, the others a title line
// each, sharing a row with the next one's title; too low a desk is rows.
func TestStack(t *testing.T) {
	area := wsapi.Rect{Width: 80, Height: 20}
	got := Stack(4, 1, area)
	want := []wsapi.Rect{{Y: 0, Width: 80, Height: 2}, {Y: 1, Width: 80, Height: 17}, {Y: 18, Width: 80, Height: 2}, {Y: 19, Width: 80, Height: 1}}
	if !slices.Equal(got, want) {
		t.Fatalf("stack %v, want %v", got, want)
	}
	if Stack(4, 1, wsapi.Rect{Width: 80, Height: 5}) != nil {
		t.Fatal("stacked on a desk too low")
	}
	workspace := wsapi.Workspace{Layout: wsapi.Stacked, Focus: "b", Windows: []wsapi.Window{{ID: "a"}, {ID: "b"}, {ID: "c"}}}
	placed := Desk(workspace, 80, 20)
	if len(placed) != 3 || placed[2].Window.ID != "b" || placed[2].Rect.Height != 18 {
		t.Fatalf("desk %+v", placed)
	}
	if low := Desk(workspace, 80, 4); len(low) != 3 || low[0].Rect.Height < 1 {
		t.Fatalf("low desk %+v", low)
	}
}
