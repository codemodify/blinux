package engine

import (
	"slices"
	"testing"
)

func TestCandidates(t *testing.T) {
	lsblk := []byte(`{"blockdevices":[
	{"path":"/dev/vda","size":68719476736,"type":"disk","model":"QEMU disk","ro":false,"mountpoints":[null]},
	{"path":"/dev/vdb","size":68719476736,"type":"disk","model":null,"ro":false,"mountpoints":[null],"children":[{"path":"/dev/vdb1","size":1,"type":"part","ro":false,"mountpoints":["/run/media/x"]}]},
	{"path":"/dev/vdc","size":1073741824,"type":"disk","model":"small","ro":false,"mountpoints":[null]},
	{"path":"/dev/sr0","size":68719476736,"type":"rom","model":"cd","ro":true,"mountpoints":["/run/archiso/bootmnt"]},
	{"path":"/dev/vdd","size":68719476736,"type":"disk","model":"","ro":false,"mountpoints":[null]}]}`)
	got, err := candidates(lsblk, 34<<30)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/dev/vda\t68719476736\tQEMU disk", "/dev/vdd\t68719476736\t(unknown model)"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}
