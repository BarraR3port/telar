package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// The templates `init` writes are generic, and the gap between them and a repo they actually fit is
// an hour of reading the project: which gate to call, which labels are free, what every agent needs
// told about the stack. That hour is exactly what an agent standing in the repo can do, so `init`
// hands it over instead of leaving a TODO.
//
// Interactive on purpose, and not `claude -p`: half of what is left is a decision that belongs to
// the human —whether this repo may be merged into without them, which base branch, which labels—
// and a headless turn would answer all of them by guessing.
func Setup(root, repo, base string) error {
	prompt, err := os.ReadFile(filepath.Join(root, ".telar", "setup.md"))
	if err != nil {
		return err
	}
	vars := map[string]string{"ROOT": root, "REPO": repo, "BASE": base, "STORE": StorePath()}
	text := os.Expand(string(prompt), func(k string) string {
		if v, ok := vars[k]; ok {
			return v
		}
		return "$" + k
	})

	cmd := exec.Command("claude", text)
	cmd.Dir = root
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	// The same preamble launchHeadless turns off: a machine-wide plugin whose charter forbids
	// writing code would spend this session explaining why it cannot do what it was opened to do.
	cmd.Env = append(os.Environ(), "RB_ORCHESTRATOR_CHARTER=off")
	return cmd.Run()
}

func offerSetup(root, repo, base string) error {
	if _, err := exec.LookPath("claude"); err != nil {
		fmt.Printf("\n`claude` is not on your PATH, so there is nobody to fill these templates in.\n"+
			"Edit %s and .telar/rules.md by hand, then `telar dry`.\n", StorePath())
		return nil
	}
	fmt.Printf("\nOpening a Claude session to fit these templates to %s.\n"+
		"It reads the repo, fills in the config and the rules, and stops at `telar dry` —\n"+
		"it launches no agents. `telar init --no-setup` skips this.\n\n", repo)
	return Setup(root, repo, base)
}
