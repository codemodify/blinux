package engine

import (
	"errors"
	"fmt"
	"path/filepath"
	"time"
)

// goBack schedules the system used before the last update. It is started as a
// trial like an update: if it does not pass its checks, the current one returns.
func goBack(s Store, st State) error {
	r, err := running(s)
	if err != nil {
		return err
	}
	previous, err := previousSystem(s, st, r.ID)
	if err != nil {
		return err
	}
	if err = checkBootSelection(st); err != nil {
		return err
	}
	for name, want := range previous.BootHashes {
		got, err := hashFile(filepath.Join("/boot/baseline", previous.Core, name))
		if err != nil || got != want {
			return fmt.Errorf("the previous system's boot file %s is missing or changed", name)
		}
	}
	i, err := s.installation()
	if err != nil {
		return err
	}
	fmt.Printf("Go back to the system from %s (kernel %s).\n", previous.Created.Local().Format("2 January 2006 15:04"), previous.Kernel)
	fmt.Println("  Homes, apps and machine settings stay as they are now.")
	fmt.Println("  Data that system services stored in /var since that update is not carried back.")
	fmt.Println("  The package versions you leave are not offered again until one of them changes.")
	if !confirm("Go back at the next restart? [y/N] ") {
		return errors.New("nothing was changed")
	}
	st.Rejected = r.ID
	st.Operation = &Operation{ID: previous.ID, Intent: "back", Phase: "publishing", Started: time.Now().UTC()}
	if err = s.save(st); err != nil {
		return err
	}
	if err = publishTrial(s, i, previous); err != nil {
		return err
	}
	fmt.Println("Ready. Restart to use the previous system.")
	return nil
}

func previousSystem(s Store, st State, runningID string) (Deployment, error) {
	var none Deployment
	if st.Pending != "" {
		return none, errors.New("an update is waiting for a restart; restart first, then go back if it does not suit you")
	}
	if runningID != st.Confirmed {
		return none, errors.New("the running system has not been accepted yet")
	}
	if st.Fallback == "" || st.Fallback == runningID {
		return none, errors.New("there is no previous system to go back to")
	}
	previous, err := s.deployment(st.Fallback)
	if err != nil {
		return none, err
	}
	current, err := s.deployment(runningID)
	if err != nil {
		return none, err
	}
	if !previous.PhysicalHealthy || previous.Slot == current.Slot || len(previous.BootHashes) == 0 {
		return none, errors.New("the previous system is not complete")
	}
	return previous, nil
}
