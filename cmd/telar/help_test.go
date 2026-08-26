package main

import (
	"strings"
	"testing"
)

// The roles are declared in four places that have no way of noticing each other: the defaults, the
// shipped template, the prompt that runs them, and the help a human reads. They drifted — for a
// while `resolve-conflicts` existed, was dispatched FIRST, and appeared in none of the docs, so the
// only way to learn the loop had a role that resolves conflicts was to read dispatch.go.
func TestEveryRoleIsShippedAndDocumented(t *testing.T) {
	for _, r := range DefaultConfig().Roles {
		t.Run(r.Name, func(t *testing.T) {
			if _, err := templates.ReadFile("templates/prompts/" + r.Name + ".md"); err != nil {
				t.Errorf("no prompt template: `telar init` writes a config that dispatches a role "+
					"with no prompt, and every run of it dies at buildPrompt (%v)", err)
			}
			body, err := templates.ReadFile("templates/telar.toml")
			if err != nil {
				t.Fatal(err)
			}
			// A role missing from the shipped template is a role turned off in every repo whose
			// block `telar init` seeds, silently — a role the config does not name is never dispatched.
			if !strings.Contains(string(body), `name = "`+r.Name+`"`) {
				t.Errorf("not in templates/telar.toml: `telar init` would ship it turned off")
			}
			if !strings.Contains(generalHelp, r.Name) {
				t.Errorf("not in `telar --help`")
			}
			if !strings.Contains(topics["roles"], r.Name) {
				t.Errorf("not in `telar help roles`")
			}
		})
	}
}

// Both are one-line contracts between a prompt somebody is invited to edit and the dispatcher that
// reads it. The help is where that invitation comes with its limits attached: edit the prompt
// freely, keep this line.
func TestTheContractsAreSpeltOut(t *testing.T) {
	all := generalHelp
	for _, name := range topicNames() {
		all += topics[name]
	}
	for _, want := range []string{"VERDICT:", "$COMPLEXITY_LEVELS", "ci_context"} {
		if !strings.Contains(all, want) {
			t.Errorf("%q is a contract the prompts must keep and no help text mentions it", want)
		}
	}
}

// Every topic `telar help` offers has to be reachable by the name it prints, and every name it
// prints has to have a topic. A map is easy to add to and easy to leave half-added to.
func TestEveryTopicNameResolves(t *testing.T) {
	for _, name := range topicNames() {
		if topics[name] == "" {
			t.Errorf("`telar help %s` offers a topic with no text", name)
		}
		if !strings.HasPrefix(topics[name], "telar help "+name) {
			t.Errorf("`telar help %s` does not open by saying which topic it is", name)
		}
	}
}
