package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Secure Boot with keys of the machine's own. The installer makes them on the data
// part, where only root reads them (and nobody at all while an encrypted disk is
// locked), and signs the boot loader with them. Every new system then also gets a
// unified kernel image: the kernel, its initramfs and its command line in one file,
// signed, so that firmware that enforces Secure Boot starts nothing else. The keys
// are enrolled in firmware that is in setup mode, Microsoft's with them, as the
// graphics cards and other devices of most machines carry firmware that Microsoft
// signed. A machine without keys (installed before this) starts as before.

const secureBootKeys = Data + "/secure-boot"

const (
	ukiName        = "baseline.efi"
	globalVariable = "8be4df61-93ca-11d2-aa0d-00e098032b8c"
)

var loaderFiles = []string{"EFI/systemd/systemd-bootx64.efi", "EFI/BOOT/BOOTX64.EFI"}

const secureBootUsage = `Usage: baseline-update secure-boot [status [--json]|enroll]

  status   Whether this machine has keys of its own, whether its firmware
           knows them, and whether it enforces Secure Boot
  enroll   Give the firmware this machine's keys, with Microsoft's, so that it
           starts only what they signed. The firmware must be in setup mode:
           clear its Secure Boot keys in its own settings first.`

// sbctl runs sbctl with the keys in dir, wherever the caller sees them: the
// installer reaches the data part elsewhere than the running system does.
func sbctl(dir string, args ...string) error {
	work, err := os.MkdirTemp("", "baseline-sbctl-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	config := ""
	for _, line := range [][2]string{{"keydir", "keys"}, {"guid", "GUID"}, {"files_db", "files.json"}, {"bundles_db", "bundles.json"}} {
		config += line[0] + ": " + filepath.Join(dir, line[1]) + "\n"
	}
	config += "landlock: false\n"
	if err = durableWrite(filepath.Join(work, "sbctl.conf"), []byte(config), 0600); err != nil {
		return err
	}
	return run("sbctl", append([]string{"--config", filepath.Join(work, "sbctl.conf")}, args...)...)
}

// makeSecureBootKeys makes the keys in dir, unless they are there.
func makeSecureBootKeys(dir string) error {
	if withSecureBoot(dir) {
		return nil
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return sbctl(dir, "--quiet", "create-keys")
}

// withSecureBoot says whether new systems get a signed kernel image.
func withSecureBoot(dir string) bool { return exists(filepath.Join(dir, "keys/db/db.key")) }

// signLoader signs the boot loader on the boot partition, in place.
func signLoader(dir, esp string) error {
	for _, name := range loaderFiles {
		if err := sbctl(dir, "--quiet", "sign", filepath.Join(esp, name)); err != nil {
			return err
		}
	}
	return nil
}

// efiVariable reads a one-byte global UEFI variable: SecureBoot or SetupMode.
func efiVariable(name string) (bool, error) {
	b, err := os.ReadFile("/sys/firmware/efi/efivars/" + name + "-" + globalVariable)
	if err != nil {
		return false, err
	}
	if len(b) != 5 { // four bytes of attributes, then the value
		return false, fmt.Errorf("%s has an unexpected size", name)
	}
	return b[4] == 1, nil
}

type secureBootStatus struct {
	Keys      bool `json:"keys"`
	SetupMode bool `json:"setup_mode"`
	Enforced  bool `json:"enforced"`
	Signed    bool `json:"signed"` // the running system has a signed kernel image
}

func readSecureBootStatus() (secureBootStatus, error) {
	var s secureBootStatus
	var err error
	s.Keys = withSecureBoot(secureBootKeys)
	if s.SetupMode, err = efiVariable("SetupMode"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return s, err
	}
	if s.Enforced, err = efiVariable("SecureBoot"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return s, err
	}
	core, err := os.ReadFile("/usr/lib/baseline/core-id")
	if err == nil {
		s.Signed = exists(filepath.Join("/boot/baseline", strings.TrimSpace(string(core)), ukiName))
	}
	return s, nil
}

func secureBootCommand(args []string) error {
	if len(args) == 0 {
		args = []string{"status"}
	}
	if args[0] == "--help" {
		fmt.Println(secureBootUsage)
		return nil
	}
	if err := rootOnly(); err != nil {
		return err
	}
	switch strings.Join(args, " ") {
	case "status", "status --json":
		s, err := readSecureBootStatus()
		if err != nil {
			return err
		}
		if len(args) == 2 {
			return json.NewEncoder(os.Stdout).Encode(s)
		}
		fmt.Printf("Keys of its own: %t\nRunning a signed system: %t\nFirmware in setup mode: %t\nSecure Boot enforced: %t\n", s.Keys, s.Signed, s.SetupMode, s.Enforced)
		return nil
	case "enroll":
		return enrollSecureBoot()
	}
	return errors.New(secureBootUsage)
}

// enrollSecureBoot gives firmware in setup mode the machine's keys. A machine that
// has none yet gets them, and its loader is signed; the firmware then waits for a
// system with a signed kernel image, which the next update builds.
func enrollSecureBoot() error {
	s, err := readSecureBootStatus()
	if err != nil {
		return err
	}
	if !s.SetupMode {
		return errors.New("the firmware is not in setup mode: clear its Secure Boot keys in its own settings, then try again")
	}
	if !s.Keys {
		if err = makeSecureBootKeys(secureBootKeys); err != nil {
			return err
		}
		if err = signLoader(secureBootKeys, "/boot"); err != nil {
			return err
		}
	}
	if !s.Signed {
		return errors.New("this machine has keys now; the next update builds a signed system, then run this again")
	}
	return sbctl(secureBootKeys, "enroll-keys", "--microsoft")
}

// setupMode says whether the firmware takes new keys now.
func setupMode() bool {
	on, err := efiVariable("SetupMode")
	return err == nil && on
}
