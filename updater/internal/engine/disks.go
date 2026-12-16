package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// disksCommand lists the disks a system can be installed on: whole disks that are
// writable, have nothing mounted and are large enough for this definition. Each line
// is the path, the size in bytes and the model, apart by tabs.
func disksCommand(args []string) error {
	if len(args) != 0 {
		return errors.New("usage: baseline-update disks")
	}
	distro, err := readDistro("/" + imageDistroFile)
	if err != nil {
		return err
	}
	out, err := exec.Command("lsblk", "-J", "-b", "-o", "PATH,SIZE,TYPE,MODEL,RO,MOUNTPOINTS").Output()
	if err != nil {
		return fmt.Errorf("lsblk: %w", err)
	}
	found, err := candidates(out, distro.minimumDisk())
	if err != nil {
		return err
	}
	for _, d := range found {
		fmt.Println(d)
	}
	return nil
}

type blockDevice struct {
	Path        string        `json:"path"`
	Size        int64         `json:"size"`
	Type        string        `json:"type"`
	Model       string        `json:"model"`
	RO          bool          `json:"ro"`
	Mountpoints []string      `json:"mountpoints"`
	Children    []blockDevice `json:"children"`
}

func (b blockDevice) mounted() bool {
	for _, m := range b.Mountpoints {
		if strings.TrimSpace(m) != "" {
			return true
		}
	}
	for _, c := range b.Children {
		if c.mounted() {
			return true
		}
	}
	return false
}

// candidates reads lsblk's JSON and gives the lines of the disks to offer.
func candidates(lsblk []byte, minimum int64) ([]string, error) {
	var tree struct {
		Devices []blockDevice `json:"blockdevices"`
	}
	if err := json.Unmarshal(lsblk, &tree); err != nil {
		return nil, fmt.Errorf("lsblk: %w", err)
	}
	var lines []string
	for _, d := range tree.Devices {
		if d.Type != "disk" || d.RO || d.Size < minimum || d.mounted() {
			continue
		}
		model := strings.TrimSpace(d.Model)
		if model == "" {
			model = "(unknown model)"
		}
		lines = append(lines, fmt.Sprintf("%s\t%d\t%s", d.Path, d.Size, model))
	}
	return lines, nil
}
