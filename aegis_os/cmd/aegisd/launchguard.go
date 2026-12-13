package main

import "aegis/internal/apps"

// launchTargetOK says whether the phone's "launch" may stop the running game and open this app: it must exist and
// must not be hidden (review R4-c M-1/M-2, R5 M-1).
func launchTargetOK(id, statePath string) bool {
	a, ok := apps.FindAppInState(id, statePath)
	return ok && !a.Hidden
}
