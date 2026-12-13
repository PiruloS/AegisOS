package update

import "path/filepath"

// Inspection describes an installed AegisOS found on mounted AEGIS_EFI (read only; nothing is written).
type Inspection struct {
	Layout  string `json:"layout"` // ab | legacy
	Active  string `json:"active_slot,omitempty"`
	Version string `json:"version,omitempty"`
	Pending bool   `json:"pending"` // there is an unconfirmed trial
}

// Inspect reads grubenv and slot.info of the installed system under u.c.EFIRoot.
func (u *Updater) Inspect() Inspection {
	env, err := ReadEnv(u.envPath())
	if err != nil || !validSlot(env["slot"]) {
		return Inspection{Layout: "legacy"}
	}
	in := Inspection{Layout: "ab", Active: env["slot"], Pending: env["trial"] != ""}
	if si, err := readSlotInfo(filepath.Join(u.efiBoot(env["slot"]), "slot.info")); err == nil {
		in.Version = si.Version
	}
	return in
}

// ApplyOffline writes pkgDir into the free slot of an installed system that is NOT running (the live ISO
// updating the disk). The active slot comes from grubenv, not from /proc/cmdline. A trial that was never
// confirmed does not block: the trial slot is not the active one, so it can be rewritten safely.
// Same checks, same write order and same rollback as Apply; user data is never touched (dest() allows only slot paths).
func (u *Updater) ApplyOffline(pkgDir string) (string, error) {
	env, err := ReadEnv(u.envPath())
	if err != nil || !validSlot(env["slot"]) {
		return "", fail(ErrLegacy, "sin grubenv valido (%v)", err)
	}
	active := env["slot"]
	return u.applyTo(pkgDir, env, active, other(active))
}
