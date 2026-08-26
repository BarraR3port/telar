package main

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

// The macOS keychain, which is where a provider's key belongs: encrypted at rest by the system,
// one copy for the whole machine, and nothing of it in a repository that is committed.
//
// The app writes it there; this reads it when a turn is launched. `security` rather than a cgo
// binding to the Security framework, for the same reason `gh` and `sc` are shelled out to — the
// binary stays dependency-free and cross-compiles.
const keychainService = "dev.telar.provider"

// keychainKey is the key stored under `account`, or "" for every way of not having one: no keychain
// on this platform, no item, a locked keychain, or an authorisation dialog nobody is there to
// answer.
//
// The timeout is the whole point of the context. A binary that is not on the item's access list
// makes macOS raise a dialog, and on a daemon running in the background there is no one looking at
// it: without a deadline the launch of a turn would block until somebody happened to notice. Five
// seconds is far longer than the read takes and far shorter than a human takes to give up.
// The one way the engine reads a stored key, indirected so a test can answer for it: everything
// else here shells out to the real keychain, and a test that did would be asking macOS to authorise
// the test binary.
var providerKey = keychainKey

func keychainKey(account string) string {
	if account == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/security",
		"find-generic-password", "-s", keychainService, "-a", account, "-w").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
