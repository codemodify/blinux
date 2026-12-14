// Package engine owns complete update transactions. Legacy installations are
// deliberately not adopted: their mutable/shared package state is incompatible.
package engine

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const Schema = 1
const Data = "/baseline"
const Metadata = Data + "/update"

var sharedVarPaths = []string{"lib/iwd", "lib/bluetooth", "lib/systemd/rfkill", "lib/system-config", "log"}

type Installation struct {
	Schema   int               `json:"schema"`
	DiskUUID string            `json:"disk_uuid"`
	ESP      string            `json:"esp_partuuid"`
	Data     string            `json:"data_partuuid"`
	Slots    map[string]string `json:"slots"`
}

type Deployment struct {
	Schema     int               `json:"schema"`
	ID         string            `json:"id"`
	Name       string            `json:"name,omitempty"` // shown in the boot menu
	Core       string            `json:"core"`
	State      string            `json:"state_generation,omitempty"`
	Slot       string            `json:"slot"`
	PartUUID   string            `json:"partuuid"`
	Kernel     string            `json:"kernel"`
	Packages   map[string]string `json:"packages"`
	BootHashes map[string]string `json:"boot_hashes"`
	CoreHash   string            `json:"core_hash,omitempty"`
	Verified   bool              `json:"verified"`
	// VerificationSkipped records that the machine could not run the VM check.
	VerificationSkipped bool      `json:"verification_skipped,omitempty"`
	PhysicalHealthy     bool      `json:"physical_healthy"`
	Created             time.Time `json:"created"`
}

func (d Deployment) StateOrCore() string {
	if d.State != "" {
		return d.State
	}
	return d.Core
}

// startable reports whether a system may be offered to the firmware: it passed the
// VM check, the machine cannot run that check, or it has already run here.
func (d Deployment) startable() bool {
	return d.Verified || d.VerificationSkipped || d.PhysicalHealthy
}

type Operation struct {
	ID      string    `json:"id"`
	Intent  string    `json:"intent"`
	Phase   string    `json:"phase"`
	Error   string    `json:"error,omitempty"`
	Started time.Time `json:"started"`
}

type State struct {
	Schema    int    `json:"schema"`
	Confirmed string `json:"confirmed"`
	Pending   string `json:"pending,omitempty"`
	Fallback  string `json:"fallback,omitempty"`
	// Rejected is the system the user went back from.
	Rejected  string     `json:"rejected,omitempty"`
	Operation *Operation `json:"operation,omitempty"`
}

type Store struct{ Root string }

var validID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,95}$`)

func idOK(s string) error {
	if !validID.MatchString(s) {
		return fmt.Errorf("invalid artifact identifier %q", s)
	}
	return nil
}

func newID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return time.Now().UTC().Format("20060102T150405") + "-" + hex.EncodeToString(b[:])
}

func readJSON(path string, value any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	d := json.NewDecoder(io.LimitReader(f, 16<<20))
	if err := d.Decode(value); err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	var extra any
	if err := d.Decode(&extra); !errors.Is(err, io.EOF) {
		return fmt.Errorf("trailing data in %s", path)
	}
	return nil
}

func durableWrite(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".baseline-write-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(mode); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func writeJSON(path string, value any) error {
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return durableWrite(path, append(b, '\n'), 0600)
}

func (s Store) state() (State, error) {
	var v State
	if err := readJSON(filepath.Join(s.Root, "state.json"), &v); err != nil {
		return v, fmt.Errorf("fresh generation installation required: %w", err)
	}
	if v.Schema != Schema {
		return v, errors.New("unsupported update state schema")
	}
	for _, id := range []string{v.Confirmed, v.Pending, v.Fallback, v.Rejected} {
		if id != "" {
			if err := idOK(id); err != nil {
				return v, err
			}
		}
	}
	if v.Confirmed == "" {
		return v, errors.New("no confirmed deployment; refusing mutation")
	}
	return v, nil
}
func (s Store) save(v State) error { return writeJSON(filepath.Join(s.Root, "state.json"), v) }
func (s Store) deployment(id string) (Deployment, error) {
	var d Deployment
	if err := idOK(id); err != nil {
		return d, err
	}
	err := readJSON(filepath.Join(s.Root, "deployments", id+".json"), &d)
	if err != nil {
		return d, err
	}
	if d.Schema != Schema || d.ID != id || (d.Slot != "a" && d.Slot != "b") {
		return d, errors.New("invalid deployment manifest")
	}
	if err := idOK(d.Core); err != nil {
		return d, err
	}
	if err := idOK(d.StateOrCore()); err != nil {
		return d, err
	}
	return d, nil
}
func (s Store) put(d Deployment) error {
	if err := idOK(d.ID); err != nil {
		return err
	}
	return writeJSON(filepath.Join(s.Root, "deployments", d.ID+".json"), d)
}
func (s Store) installation() (Installation, error) {
	var i Installation
	err := readJSON(filepath.Join(s.Root, "installation.json"), &i)
	if err != nil {
		return i, err
	}
	if i.Schema != Schema || i.DiskUUID == "" || i.ESP == "" || i.Data == "" || i.Slots["a"] == "" || i.Slots["b"] == "" {
		return i, errors.New("invalid installation identity")
	}
	return i, nil
}
func (s Store) lock() (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(s.Root, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("another update, or the check after starting, is running: %w", err)
	}
	return f, nil
}

// lockAfterStart is lock for a person's command. Right after starting, the machine still
// checks itself; the command waits for that instead of failing.
func (s Store) lockAfterStart(checking func() bool, pause time.Duration) (*os.File, error) {
	for told := false; ; told = true {
		busy := checking() // asked first: a check that ends in between leaves the lock free
		lock, err := s.lock()
		if err == nil || !busy {
			return lock, err
		}
		if !told {
			fmt.Println("The system is still checking itself after starting. Waiting for that to finish.")
		}
		time.Sleep(pause)
	}
}

// startCheck says whether the check after starting is running or about to. systemd ends
// it after some minutes at the latest.
func startCheck() bool {
	out, err := exec.Command("systemctl", "show", "-P", "ActiveState", "-P", "Job", "baseline-update-health.service").Output()
	return err == nil && checkRunning(string(out))
}

func checkRunning(shown string) bool {
	for _, value := range strings.Fields(shown) {
		if n, err := strconv.Atoi(value); value == "activating" || err == nil && n != 0 {
			return true
		}
	}
	return false
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// treeHash includes directories, permissions and link targets, not just bytes.
// Mounted runtime state is never part of an immutable payload tree.
func treeHash(root string) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(root, func(p string, de os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, e := filepath.Rel(root, p)
		if e != nil {
			return e
		}
		info, e := de.Info()
		if e != nil {
			return e
		}
		fmt.Fprintf(h, "%s\x00%o\x00", rel, info.Mode())
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			fmt.Fprintf(h, "%d:%d\x00", st.Uid, st.Gid)
		}
		attributes, e := inodeAttributes(p)
		if e != nil {
			return e
		}
		fmt.Fprintf(h, "attributes:%d\x00", len(attributes))
		for _, attribute := range attributes {
			fmt.Fprintf(h, "%d:%s%d:", len(attribute.name), attribute.name, len(attribute.value))
			h.Write(attribute.value)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, e := os.Readlink(p)
			if e != nil {
				return e
			}
			io.WriteString(h, target)
		} else if info.Mode().IsRegular() {
			fmt.Fprintf(h, "bytes:%d\x00", info.Size())
			f, e := os.Open(p)
			if e != nil {
				return e
			}
			_, e = io.Copy(h, f)
			f.Close()
			if e != nil {
				return e
			}
		}
		io.WriteString(h, "\x00")
		return nil
	})
	return hex.EncodeToString(h.Sum(nil)), err
}

func packageInventory(root string) (map[string]string, error) {
	result := map[string]string{}
	dirs, err := os.ReadDir(filepath.Join(root, "var/lib/pacman/local"))
	if err != nil {
		return nil, err
	}
	for _, dir := range dirs {
		if !dir.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(root, "var/lib/pacman/local", dir.Name(), "desc"))
		if err != nil {
			return nil, err
		}
		v := descFields(string(b))
		if len(v["NAME"]) > 0 && len(v["VERSION"]) > 0 {
			result[v["NAME"][0]] = v["VERSION"][0]
		}
	}
	return result, nil
}
func descFields(text string) map[string][]string {
	r := map[string][]string{}
	key := ""
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "%") && strings.HasSuffix(line, "%") {
			key = strings.Trim(line, "%")
		} else if line != "" && key != "" {
			r[key] = append(r[key], line)
		}
	}
	return r
}
func sortedKeys(m map[string]string) []string {
	r := make([]string, 0, len(m))
	for k := range m {
		r = append(r, k)
	}
	sort.Strings(r)
	return r
}

func (s Store) coreTarget(st State, running Deployment) (string, error) {
	confirmed, err := s.deployment(st.Confirmed)
	if err != nil {
		return "", err
	}
	if running.Core != confirmed.Core {
		return "", errors.New("current boot has not been confirmed; preserving its fallback")
	}
	if st.Pending != "" {
		pending, err := s.deployment(st.Pending)
		if err != nil {
			return "", err
		}
		if pending.Core != running.Core {
			return "", errors.New("a core update is already scheduled; reboot and finish its health assessment first")
		}
	}
	if running.Slot == "a" {
		return "b", nil
	}
	return "a", nil
}
