package atlogin

import "testing"

func TestModes(t *testing.T) {
	folder := t.TempDir()
	if Mode(folder) != Off || IsOn(folder) {
		t.Fatal("no file: not off")
	}
	for _, mode := range []string{On, Console, Off, Console} {
		if err := Set(folder, mode); err != nil {
			t.Fatal(err)
		}
		if got := Mode(folder); got != mode {
			t.Fatalf("set %s, read %s", mode, got)
		}
	}
	if Set(folder, "sometimes") == nil {
		t.Fatal("an unknown mode was taken")
	}
}
